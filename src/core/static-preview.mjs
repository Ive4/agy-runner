import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { normalizeWorkspacePath } from './paths.mjs';

const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.htm': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.cjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.map': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.gif': 'image/gif',
  '.webp': 'image/webp',
  '.ico': 'image/x-icon',
  '.woff': 'font/woff',
  '.woff2': 'font/woff2',
  '.ttf': 'font/ttf',
  '.otf': 'font/otf',
  '.txt': 'text/plain; charset=utf-8',
  '.xml': 'application/xml; charset=utf-8',
  '.pdf': 'application/pdf',
  '.wasm': 'application/wasm',
  '.mp4': 'video/mp4',
  '.webm': 'video/webm',
  '.mp3': 'audio/mpeg',
  '.wav': 'audio/wav',
};

function getMimeType(filePath) {
  return MIME_TYPES[path.extname(filePath).toLowerCase()] || 'application/octet-stream';
}

function isInsideRoot(rootDir, targetPath) {
  return targetPath === rootDir || targetPath.startsWith(`${rootDir}${path.sep}`);
}

export function createStaticPreviewManager() {
  const servers = new Map();

  async function ensurePreviewServer(rootDir) {
    const normalizedRoot = normalizeWorkspacePath(rootDir);
    if (!normalizedRoot || !fs.existsSync(normalizedRoot)) {
      throw new Error(`Preview root does not exist: ${String(rootDir)}`);
    }
    const stat = fs.statSync(normalizedRoot);
    if (!stat.isDirectory()) {
      throw new Error(`Preview root is not a directory: ${normalizedRoot}`);
    }

    const existing = servers.get(normalizedRoot);
    if (existing && existing.server.listening) {
      return { url: existing.url, port: existing.port, rootDir: existing.rootDir };
    }

    const server = http.createServer((req, res) => {
      if (req.method !== 'GET' && req.method !== 'HEAD') {
        res.writeHead(405, { 'Content-Type': 'text/plain; charset=utf-8' });
        res.end('Method Not Allowed');
        return;
      }

      const rawUrl = req.url || '/';
      const queryIndex = rawUrl.indexOf('?');
      const rawPath = queryIndex >= 0 ? rawUrl.slice(0, queryIndex) : rawUrl;

      let decodedPath;
      try {
        decodedPath = decodeURIComponent(rawPath);
      } catch {
        res.writeHead(400, { 'Content-Type': 'text/plain; charset=utf-8' });
        res.end('Bad Request');
        return;
      }

      if (decodedPath.includes('\0')) {
        res.writeHead(403, { 'Content-Type': 'text/plain; charset=utf-8' });
        res.end('Forbidden');
        return;
      }

      // Resolve against rootDir using raw decoded path before URL collapsing to block /../../ escapes.
      const relativeRequest = decodedPath.replace(/^\/+/, '');
      const candidate = path.resolve(normalizedRoot, relativeRequest);

      if (!isInsideRoot(normalizedRoot, candidate)) {
        res.writeHead(403, { 'Content-Type': 'text/plain; charset=utf-8' });
        res.end('Forbidden');
        return;
      }

      let fileToServe = null;
      try {
        if (fs.existsSync(candidate)) {
          const realCandidate = fs.realpathSync(candidate);
          if (!isInsideRoot(normalizedRoot, realCandidate)) {
            res.writeHead(403, { 'Content-Type': 'text/plain; charset=utf-8' });
            res.end('Forbidden');
            return;
          }
          const targetStat = fs.statSync(realCandidate);
          if (targetStat.isDirectory()) {
            const indexCandidate = path.join(realCandidate, 'index.html');
            if (fs.existsSync(indexCandidate) && fs.statSync(indexCandidate).isFile()) {
              fileToServe = indexCandidate;
            }
          } else if (targetStat.isFile()) {
            fileToServe = realCandidate;
          }
        }
      } catch {
        fileToServe = null;
      }

      if (!fileToServe && path.extname(decodedPath) === '') {
        const spaIndex = path.join(normalizedRoot, 'index.html');
        try {
          if (fs.existsSync(spaIndex)) {
            const realIndex = fs.realpathSync(spaIndex);
            if (isInsideRoot(normalizedRoot, realIndex) && fs.statSync(realIndex).isFile()) {
              fileToServe = realIndex;
            }
          }
        } catch {
          fileToServe = null;
        }
      }

      if (!fileToServe) {
        res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' });
        res.end('Not Found');
        return;
      }

      try {
        const fileStat = fs.statSync(fileToServe);
        res.writeHead(200, {
          'Content-Type': getMimeType(fileToServe),
          'Content-Length': fileStat.size,
          'Cache-Control': 'no-cache',
        });
        if (req.method === 'HEAD') {
          res.end();
          return;
        }
        const stream = fs.createReadStream(fileToServe);
        stream.on('error', () => {
          if (!res.headersSent) {
            res.writeHead(500, { 'Content-Type': 'text/plain; charset=utf-8' });
          }
          res.end();
        });
        stream.pipe(res);
      } catch {
        res.writeHead(500, { 'Content-Type': 'text/plain; charset=utf-8' });
        res.end('Internal Server Error');
      }
    });

    await new Promise((resolve, reject) => {
      server.once('error', reject);
      server.listen(0, '127.0.0.1', () => {
        server.off('error', reject);
        resolve();
      });
    });

    const addr = server.address();
    const port = addr.port;
    const url = `http://127.0.0.1:${port}`;
    const entry = { server, url, port, rootDir: normalizedRoot };
    servers.set(normalizedRoot, entry);
    return { url, port, rootDir: normalizedRoot };
  }

  function listPreviews() {
    return Array.from(servers.values())
      .filter((entry) => entry.server.listening)
      .map(({ url, port, rootDir }) => ({ url, port, rootDir }));
  }

  async function closeAll() {
    const entries = Array.from(servers.values());
    servers.clear();
    await Promise.all(
      entries.map(
        ({ server }) =>
          new Promise((resolve) => {
            if (!server.listening) {
              resolve();
              return;
            }
            server.close(() => resolve());
          }),
      ),
    );
  }

  return {
    ensurePreviewServer,
    listPreviews,
    closeAll,
  };
}
