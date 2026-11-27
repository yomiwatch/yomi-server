// After a fresh sign-in the browser passes once through Yomi Connect's /remember
// page, so it remembers this server ("Go to your server", the QR route). Nothing
// personal goes along: only the server's origin and name, the name in the
// fragment so it never reaches Connect's logs.

import { BASE } from "../appPath";

export interface RememberEnv {
  /** From GET /web/server; empty when the server is not registered at Connect. */
  rememberUrl: string;
  origin: string;
  serverName: string;
  /** Router path (with search) to come back to, below /web; starts with "/". */
  back: string;
  standalone: boolean;
  dev: boolean;
}

/** The /remember URL, or null when rememberUrl is empty, the app runs standalone, or dev. */
export function rememberTarget(env: RememberEnv): string | null {
  // Connect only accepts https server and back URLs.
  if (!env.rememberUrl || env.standalone || env.dev || !env.origin.startsWith("https:")) return null;
  const enc = encodeURIComponent;
  return `${env.rememberUrl}?server=${enc(env.origin)}&back=${enc(env.origin + BASE + env.back)}#name=${enc(env.serverName)}`;
}
