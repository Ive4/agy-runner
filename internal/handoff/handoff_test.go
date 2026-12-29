package handoff

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"agy-runner/internal/model"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

func TestPromptsAndDispatchTiers(t *testing.T) {
	regPrompt := BuildRegisterPrompt(model.BuildRegisterPromptOptions{
		WorkspacePath: "/tmp/my-app",
		DisplayName:   "My App",
	})
	if !strings.Contains(regPrompt, "runner_register_project") || !strings.Contains(regPrompt, "/tmp/my-app") {
		t.Fatalf("unexpected register prompt:\n%s", regPrompt)
	}

	port5173 := 5173
	syncPrompt := BuildSyncPrompt(model.BuildSyncPromptOptions{
		WorkspacePath: "/tmp/my-app",
		DisplayName:   "My App",
		CurrentProject: &model.Project{
			Services: []model.ServiceSpec{
				{ID: "web", Name: "Web", Command: "npm run dev", ExpectedPort: &port5173},
			},
		},
	})
	if !strings.Contains(syncPrompt, "runner_upsert_item") || !strings.Contains(syncPrompt, "5173") {
		t.Fatalf("unexpected sync prompt:\n%s", syncPrompt)
	}

	exit1 := 1
	errSummary := "启动失败 (1)"
	fixPrompt := BuildFixPrompt(model.BuildFixPromptOptions{
		WorkspacePath: "/tmp/my-app",
		Kind:          "service",
		ItemID:        "web",
		ItemName:      "Web Dev",
		Command:       "npm run dev",
		RuntimeState: &model.RuntimeSnapshot{
			Status:       "error",
			ExitCode:     &exit1,
			ErrorSummary: &errSummary,
		},
		TailOutput: "Error: Cannot find module vite",
	})
	for _, want := range []string{"npm run dev", "Cannot find module vite", "runner_upsert_item", "runner_trigger_item", "1"} {
		if !strings.Contains(fixPrompt, want) {
			t.Fatalf("fix prompt missing %q:\n%s", want, fixPrompt)
		}
	}

	ctx := context.Background()

	// Tier 3: graceful modal fallback
	dFallback := &Dispatcher{
		ExecFn: func(context.Context, string, []string, []string) bool { return false },
	}
	fallback := dFallback.DispatchAITask(ctx, model.DispatchAITaskOptions{
		Prompt: fixPrompt,
		Title:  "Fix Web",
		Env:    map[string]string{},
	})
	wantFallback := model.DispatchAITaskResult{
		Dispatched: false,
		Mode:       "modal",
		Prompt:     fixPrompt,
		Title:      "Fix Web",
	}
	if !reflect.DeepEqual(fallback, wantFallback) {
		t.Fatalf("tier 3 mismatch:\ngot:  %+v\nwant: %+v", fallback, wantFallback)
	}

	// Tier 1: send straight into current conversation via ANTIGRAVITY_AGENTAPI_EXE
	var capturedExe string
	var capturedArgs []string
	dTier1 := &Dispatcher{
		ExecFn: func(_ context.Context, exe string, args []string, _ []string) bool {
			capturedExe = exe
			capturedArgs = append([]string(nil), args...)
			return true
		},
	}
	tier1 := dTier1.DispatchAITask(ctx, model.DispatchAITaskOptions{
		Prompt:         fixPrompt,
		Title:          "Fix Web",
		ConversationID: "conv-current-1",
		Env:            map[string]string{"ANTIGRAVITY_AGENTAPI_EXE": "/opt/agy/agentapi-bin"},
	})
	if !tier1.Dispatched || tier1.Mode != "current_conversation" || tier1.ConversationID != "conv-current-1" {
		t.Fatalf("unexpected tier 1 result: %+v", tier1)
	}
	if capturedExe != "/opt/agy/agentapi-bin" {
		t.Fatalf("unexpected tier 1 exe: %q", capturedExe)
	}
	wantArgs := []string{"agentapi", "send-message", "--title", "Fix Web", "conv-current-1", fixPrompt}
	if !reflect.DeepEqual(capturedArgs, wantArgs) {
		t.Fatalf("tier 1 args mismatch:\ngot:  %#v\nwant: %#v", capturedArgs, wantArgs)
	}

	// Reject invalid conversationId (starts with '-')
	badCIDCalled := false
	dBadCID := &Dispatcher{
		ExecFn: func(context.Context, string, []string, []string) bool {
			badCIDCalled = true
			return true
		},
	}
	resBadCID := dBadCID.DispatchAITask(ctx, model.DispatchAITaskOptions{
		Prompt:         "hi",
		Title:          "Test",
		ConversationID: "-bad",
		Env:            map[string]string{},
	})
	if badCIDCalled || resBadCID.Mode != "modal" {
		t.Fatalf("expected leading-dash conversationId rejected, called=%v res=%+v", badCIDCalled, resBadCID)
	}

	// Tier 2: Connect RPC CreateConversation
	var capturedURL string
	var capturedProto string
	var capturedCSRF string
	var capturedBody map[string]any

	dTier2 := &Dispatcher{
		ExecFn: func(context.Context, string, []string, []string) bool { return false },
		HTTPClient: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			capturedURL = req.URL.String()
			capturedProto = req.Header.Get("Connect-Protocol-Version")
			capturedCSRF = req.Header.Get("x-antigravity-csrf-token")
			raw, _ := io.ReadAll(req.Body)
			_ = json.Unmarshal(raw, &capturedBody)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{"conversation":{"id":"conv-42"}}`)),
			}, nil
		}),
	}
	tier2 := dTier2.DispatchAITask(ctx, model.DispatchAITaskOptions{
		Prompt:    fixPrompt,
		Title:     "Fix Web",
		ProjectID: "deadbeef1234", // 12-char local hash must NOT be forwarded
		Env: map[string]string{
			"ANTIGRAVITY_LS_ADDRESS": "127.0.0.1:49999",
			"ANTIGRAVITY_CSRF_TOKEN": "secret-csrf",
		},
	})
	if capturedURL != "http://127.0.0.1:49999/product.v1.ConversationService/CreateConversation" {
		t.Fatalf("unexpected tier 2 URL: %q", capturedURL)
	}
	if capturedProto != "1" || capturedCSRF != "secret-csrf" {
		t.Fatalf("unexpected tier 2 headers: proto=%q csrf=%q", capturedProto, capturedCSRF)
	}
	if capturedBody["title"] != "Fix Web" {
		t.Fatalf("unexpected tier 2 title: %#v", capturedBody["title"])
	}
	if _, hasPID := capturedBody["projectId"]; hasPID {
		t.Fatalf("local 12-char projectId must not be forwarded: %#v", capturedBody)
	}
	if !tier2.Dispatched || tier2.Mode != "new_conversation" || tier2.ConversationID != "conv-42" {
		t.Fatalf("unexpected tier 2 result: %+v", tier2)
	}
}
