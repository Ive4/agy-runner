//go:build windows

package portprobe

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"agy-runner/internal/model"
)

const (
	afInet  = 2
	afInet6 = 23

	tcpTableOwnerPIDListener = 3
	errorInsufficientBuffer  = 122

	processQueryInformation        = 0x0400
	processVMRead                  = 0x0010
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259

	processBasicInformationClass = 0
	maxUnicodeStringBytes        = 64 * 1024
)

// Offsets inside PEB and RTL_USER_PROCESS_PARAMETERS depend on pointer width.
const (
	ptrSize = unsafe.Sizeof(uintptr(0))
)

var (
	pebProcessParamsOffset uintptr
	paramsCurDirOffset     uintptr
	paramsCmdLineOffset    uintptr
)

func init() {
	if ptrSize == 8 {
		// 64-bit Windows layout
		pebProcessParamsOffset = 0x20
		paramsCurDirOffset = 0x38
		paramsCmdLineOffset = 0x70
	} else {
		// 32-bit Windows layout
		pebProcessParamsOffset = 0x10
		paramsCurDirOffset = 0x24
		paramsCmdLineOffset = 0x40
	}
}

var (
	modIphlpapi = syscall.NewLazyDLL("iphlpapi.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modNtdll    = syscall.NewLazyDLL("ntdll.dll")

	procGetExtendedTcpTable          = modIphlpapi.NewProc("GetExtendedTcpTable")
	procOpenProcess                  = modKernel32.NewProc("OpenProcess")
	procQueryFullProcessImageNameW   = modKernel32.NewProc("QueryFullProcessImageNameW")
	procReadProcessMemory            = modKernel32.NewProc("ReadProcessMemory")
	procGetExitCodeProcess           = modKernel32.NewProc("GetExitCodeProcess")
	procNtQueryInformationProcess    = modNtdll.NewProc("NtQueryInformationProcess")
)

type mibTCPRowOwnerPID struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwningPID  uint32
}

type mibTCP6RowOwnerPID struct {
	LocalAddr     [16]byte
	LocalScopeID  uint32
	LocalPort     uint32
	RemoteAddr    [16]byte
	RemoteScopeID uint32
	RemotePort    uint32
	State         uint32
	OwningPID     uint32
}

type processBasicInformation struct {
	ExitStatus                   uintptr
	PebBaseAddress               uintptr
	AffinityMask                 uintptr
	BasePriority                 uintptr
	UniqueProcessID              uintptr
	InheritedFromUniqueProcessID uintptr
}

type unicodeString struct {
	Length        uint16
	MaximumLength uint16
	Buffer        uintptr
}

func ntohsPort(raw uint32) int {
	p := uint16(raw & 0xFFFF)
	return int((p >> 8) | (p << 8))
}

func fetchTCPTable(af uint32) ([]byte, error) {
	var size uint32 = 16 * 1024
	for attempt := 0; attempt < 6; attempt++ {
		buf := make([]byte, size)
		ret, _, _ := procGetExtendedTcpTable.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&size)),
			0,
			uintptr(af),
			tcpTableOwnerPIDListener,
			0,
		)
		if ret == 0 {
			return buf, nil
		}
		if ret != errorInsufficientBuffer {
			return nil, fmt.Errorf("GetExtendedTcpTable(af=%d) failed with code %d", af, ret)
		}
		size += 4096
	}
	return nil, fmt.Errorf("GetExtendedTcpTable(af=%d) exceeded retry limit", af)
}

func captureSnapshot(_ context.Context) (*model.PortSnapshot, error) {
	snap := &model.PortSnapshot{
		CapturedAtMs: time.Now().UnixMilli(),
		Listeners:    make(map[int][]model.ListenerInfo),
		Processes:    make(map[int]model.ProcessInfo),
	}

	var firstErr error

	// AF_INET (IPv4)
	if buf, err := fetchTCPTable(afInet); err == nil && len(buf) >= 4 {
		numEntries := int(binary.LittleEndian.Uint32(buf[:4]))
		rowSize := int(unsafe.Sizeof(mibTCPRowOwnerPID{}))
		if numEntries > 0 && 4+numEntries*rowSize <= len(buf) {
			rows := unsafe.Slice((*mibTCPRowOwnerPID)(unsafe.Pointer(&buf[4])), numEntries)
			for _, row := range rows {
				port := ntohsPort(row.LocalPort)
				pid := int(row.OwningPID)
				if port <= 0 || port > 65535 || pid <= 0 {
					continue
				}
				ipBytes := (*[4]byte)(unsafe.Pointer(&row.LocalAddr))
				addr := net.IPv4(ipBytes[0], ipBytes[1], ipBytes[2], ipBytes[3]).String()
				snap.Listeners[port] = append(snap.Listeners[port], model.ListenerInfo{
					Port:    port,
					PID:     pid,
					Address: addr,
					Family:  "tcp4",
				})
				if _, ok := snap.Processes[pid]; !ok {
					snap.Processes[pid] = inspectProcessWindows(pid)
				}
			}
		}
	} else if err != nil {
		firstErr = err
	}

	// AF_INET6 (IPv6)
	if buf, err := fetchTCPTable(afInet6); err == nil && len(buf) >= 4 {
		numEntries := int(binary.LittleEndian.Uint32(buf[:4]))
		rowSize := int(unsafe.Sizeof(mibTCP6RowOwnerPID{}))
		if numEntries > 0 && 4+numEntries*rowSize <= len(buf) {
			rows := unsafe.Slice((*mibTCP6RowOwnerPID)(unsafe.Pointer(&buf[4])), numEntries)
			for _, row := range rows {
				port := ntohsPort(row.LocalPort)
				pid := int(row.OwningPID)
				if port <= 0 || port > 65535 || pid <= 0 {
					continue
				}
				addr := net.IP(row.LocalAddr[:]).String()
				snap.Listeners[port] = append(snap.Listeners[port], model.ListenerInfo{
					Port:    port,
					PID:     pid,
					Address: addr,
					Family:  "tcp6",
				})
				if _, ok := snap.Processes[pid]; !ok {
					snap.Processes[pid] = inspectProcessWindows(pid)
				}
			}
		}
	} else if err != nil && firstErr == nil {
		firstErr = err
	}

	if len(snap.Listeners) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return snap, nil
}

func readProcessMemoryExact(handle syscall.Handle, addr uintptr, dst []byte) bool {
	if addr == 0 || len(dst) == 0 {
		return false
	}
	var bytesRead uintptr
	r, _, _ := procReadProcessMemory.Call(
		uintptr(handle),
		addr,
		uintptr(unsafe.Pointer(&dst[0])),
		uintptr(len(dst)),
		uintptr(unsafe.Pointer(&bytesRead)),
	)
	return r != 0 && bytesRead == uintptr(len(dst))
}

func readUnicodeString(handle syscall.Handle, addr uintptr) string {
	var us unicodeString
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&us)), unsafe.Sizeof(us))
	if !readProcessMemoryExact(handle, addr, raw) {
		return ""
	}
	if us.Length == 0 || us.Length%2 != 0 || int(us.Length) > maxUnicodeStringBytes || us.Buffer == 0 {
		return ""
	}
	buf := make([]byte, us.Length)
	if !readProcessMemoryExact(handle, us.Buffer, buf) {
		return ""
	}
	u16 := make([]uint16, len(buf)/2)
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(buf[i*2 : i*2+2])
	}
	return syscall.UTF16ToString(u16)
}

func queryProcessImageName(handle syscall.Handle) string {
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r, _, _ := procQueryFullProcessImageNameW.Call(
		uintptr(handle),
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r == 0 || size == 0 {
		return ""
	}
	return filepath.Base(syscall.UTF16ToString(buf[:size]))
}

func inspectProcessWindows(pid int) model.ProcessInfo {
	info := model.ProcessInfo{PID: pid}
	if pid <= 0 {
		return info
	}

	canReadVM := true
	h, _, _ := procOpenProcess.Call(
		uintptr(processQueryInformation|processVMRead),
		0,
		uintptr(uint32(pid)),
	)
	if h == 0 {
		canReadVM = false
		h, _, _ = procOpenProcess.Call(
			uintptr(processQueryLimitedInformation),
			0,
			uintptr(uint32(pid)),
		)
		if h == 0 {
			return info
		}
	}
	handle := syscall.Handle(h)
	defer func() { _ = syscall.CloseHandle(handle) }()

	info.Name = queryProcessImageName(handle)
	if !canReadVM {
		return info
	}

	var pbi processBasicInformation
	var retLen uint32
	status, _, _ := procNtQueryInformationProcess.Call(
		uintptr(handle),
		processBasicInformationClass,
		uintptr(unsafe.Pointer(&pbi)),
		unsafe.Sizeof(pbi),
		uintptr(unsafe.Pointer(&retLen)),
	)
	if status != 0 || pbi.PebBaseAddress == 0 {
		return info
	}

	var procParams uintptr
	ppRaw := unsafe.Slice((*byte)(unsafe.Pointer(&procParams)), ptrSize)
	if !readProcessMemoryExact(handle, pbi.PebBaseAddress+pebProcessParamsOffset, ppRaw) || procParams == 0 {
		return info
	}

	if cwd := readUnicodeString(handle, procParams+paramsCurDirOffset); cwd != "" {
		info.Cwd = stripTrailingSeps(cwd)
	}
	info.CommandLine = readUnicodeString(handle, procParams+paramsCmdLineOffset)
	return info
}

func isPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, _, err := procOpenProcess.Call(
		uintptr(processQueryLimitedInformation),
		0,
		uintptr(uint32(pid)),
	)
	if h == 0 {
		return err == syscall.ERROR_ACCESS_DENIED
	}
	handle := syscall.Handle(h)
	defer func() { _ = syscall.CloseHandle(handle) }()

	var exitCode uint32
	r, _, _ := procGetExitCodeProcess.Call(uintptr(handle), uintptr(unsafe.Pointer(&exitCode)))
	if r == 0 {
		return false
	}
	return exitCode == stillActive
}

func terminatePID(ctx context.Context, pid int, graceMs int) bool {
	if pid <= 0 {
		return false
	}
	if !isPIDAlive(pid) {
		return true
	}

	killCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	cmd := exec.CommandContext(killCtx, "taskkill", "/PID", strconv.Itoa(pid), "/T", "/F")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()

	if graceMs < 50 {
		graceMs = 50
	}
	deadline := time.Now().Add(time.Duration(graceMs) * time.Millisecond)
	for time.Now().Before(deadline) {
		if !isPIDAlive(pid) {
			return true
		}
		select {
		case <-ctx.Done():
			return !isPIDAlive(pid)
		case <-time.After(50 * time.Millisecond):
		}
	}
	return !isPIDAlive(pid)
}
