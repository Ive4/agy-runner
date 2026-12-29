import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';

/**
 * Dynamically load the official `sidecar_sdk` module without a top-level static import,
 * so Standalone mode can run cleanly outside the Antigravity host.
 *
 * @param {{ importFn?: (specifier: string) => Promise<unknown>, resolveFn?: (specifier: string) => string }} [options]
 * @returns {Promise<{ SidecarApp: Function, Response: Function }>}
 */
export async function loadSidecarSdk(options = {}) {
  const importModule = options.importFn ?? ((specifier) => import(specifier));
  const resolveModule = options.resolveFn ?? ((specifier) => createRequire(import.meta.url).resolve(specifier));

  let esmError;
  try {
    const mod = await importModule('sidecar_sdk');
    if (mod && typeof mod.SidecarApp === 'function') {
      return mod;
    }
    esmError = new Error('Loaded sidecar_sdk module does not export SidecarApp.');
  } catch (error) {
    esmError = error;
  }

  try {
    const resolvedPath = resolveModule('sidecar_sdk');
    const fileUrl = resolvedPath.startsWith('file://')
      ? resolvedPath
      : pathToFileURL(resolvedPath).href;
    const mod = await importModule(fileUrl);
    if (!mod || typeof mod.SidecarApp !== 'function') {
      throw new Error('Resolved sidecar_sdk module does not export SidecarApp.');
    }
    return mod;
  } catch (fallbackError) {
    const esmReason = esmError instanceof Error ? esmError.message : String(esmError);
    const fallbackReason = fallbackError instanceof Error ? fallbackError.message : String(fallbackError);
    throw new Error(
      `Failed to load sidecar_sdk (ESM: ${esmReason}; createRequire fallback: ${fallbackReason})`,
      { cause: fallbackError },
    );
  }
}
