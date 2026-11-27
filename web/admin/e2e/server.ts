// Starts the real yomi-server for the end-to-end specs: builds the Go binary
// (with the admin UI and, for web/app's specs, the web version from the last
// `npm run build` embedded), creates temp
// config/media/transcode folders with one tiny MKV made by ffmpeg, and runs
// it with a custom URL (so the TV API is plain http and no certificate is
// requested) on a free port. Yomi Connect points at a closed local port,
// so nothing goes out to the network.
import { spawn, spawnSync, type ChildProcess } from "node:child_process";
import { closeSync, existsSync, mkdirSync, mkdtempSync, openSync, readFileSync, realpathSync, rmSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
/** The repository root (web/admin/e2e → ../../..). */
const repoRoot = resolve(here, "../../..");
const adminIndex = join(repoRoot, "internal/adminui/dist/index.html");
const webIndex = join(repoRoot, "internal/webapp/dist/index.html");

/** The tools the real server needs that are missing from the PATH. */
export function missingTools(): string[] {
  const probes: [string, string[]][] = [
    ["go", ["version"]],
    ["ffmpeg", ["-version"]],
    ["ffprobe", ["-version"]],
  ];
  return probes.filter(([cmd, args]) => spawnSync(cmd, args, { stdio: "ignore" }).status !== 0).map(([cmd]) => cmd);
}

/** A reason to skip the real-server specs, or undefined when they can run. */
export function skipReason(): string | undefined {
  const missing = missingTools();
  return missing.length > 0 ? `needs ${missing.join(", ")} in the PATH` : undefined;
}

export interface StartOptions {
  /**
   * Also require the web version's build (web/app's specs, and the admin
   * specs that sign in: that happens on the web version's page); the admin
   * UI's is always required.
   */
  webApp?: boolean;
}

export interface RunningServer {
  /** The admin UI, e.g. http://127.0.0.1:12345/admin/. */
  adminURL: string;
  /** Base of the admin API, e.g. http://127.0.0.1:12345/admin/api/v1. */
  adminAPI: string;
  /** Base of the TV API, e.g. http://127.0.0.1:12346/api/v1. */
  tvAPI: string;
  /**
   * The web version on the port, e.g. http://localhost:12346/. Over plain
   * http the user cookie is the plain yomi_user (no Secure).
   */
  webURL: string;
  /** The media folder (the container's /media). */
  mediaDir: string;
  stop(): Promise<void>;
}

/**
 * The origin of url, for the Origin header of a change sent from Node: a
 * browser sends it itself, Node does not, and the server refuses changes
 * on the admin and web API (or with a session cookie) without the
 * request's own origin (403 origin_mismatch).
 */
export function originOf(url: string): string {
  return new URL(url).origin;
}

/**
 * The user cookie a response set (POST /setup, or a sign-in at
 * /api/v1/web/login), as a Cookie header value for calls from Node. Over
 * plain http it is yomi_user; it is the one session for the admin API too.
 */
export function userCookie(res: Response): string {
  const c = res.headers
    .getSetCookie()
    .map((h) => h.split(";")[0])
    .find((h) => h.startsWith("yomi_user="));
  if (!c) throw new Error(`no yomi_user cookie in the ${res.status} response`);
  return c;
}

function freePort(): Promise<number> {
  return new Promise((ok, fail) => {
    const s = createServer();
    s.once("error", fail);
    s.listen(0, "127.0.0.1", () => {
      const addr = s.address();
      const port = typeof addr === "object" && addr ? addr.port : 0;
      s.close(() => ok(port));
    });
  });
}

function run(cmd: string, args: string[], cwd: string): void {
  const r = spawnSync(cmd, args, { cwd, encoding: "utf8" });
  if (r.status !== 0) {
    throw new Error(`${cmd} ${args.join(" ")} failed (${r.status ?? r.signal}):\n${r.stderr || r.stdout}`);
  }
}

/** Makes a one-second 160×120 MKV with a silent audio track. */
function makeVideo(path: string, cwd: string): void {
  run(
    "ffmpeg",
    [
      "-hide_banner", "-loglevel", "error", "-y",
      "-f", "lavfi", "-i", "color=c=black:s=160x120:r=10:d=1",
      "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo",
      "-t", "1", "-shortest",
      path,
    ],
    cwd,
  );
}

/** The server could not bind its port (taken since freePort checked it). */
class PortInUseError extends Error {}

const bindFailed = /already in use/i;

function readLog(logPath: string): string {
  return existsSync(logPath) ? readFileSync(logPath, "utf8") : "";
}

async function waitForSetup(adminAPI: string, child: ChildProcess, logPath: string): Promise<void> {
  const until = Date.now() + 90_000;
  while (Date.now() < until) {
    if (child.exitCode !== null || child.signalCode !== null) break;
    try {
      // A timeout: something else on the port may accept and never answer.
      const res = await fetch(`${adminAPI}/setup`, { signal: AbortSignal.timeout(2_000) });
      if (res.ok) {
        // An answer is only ours if this server bound its port and still
        // runs: otherwise another process answered on a port it failed to
        // bind.
        if (bindFailed.test(readLog(logPath))) break;
        if (child.exitCode === null && child.signalCode === null) return;
      }
    } catch {
      // Not listening yet.
    }
    await new Promise((r) => setTimeout(r, 250));
  }
  const log = readLog(logPath);
  const tail = log.split("\n").slice(-40).join("\n");
  const message = `yomi-server did not come up (exit code ${child.exitCode}). Last log lines:\n${tail}`;
  throw bindFailed.test(log) ? new PortInUseError(message) : new Error(message);
}

/**
 * Children still running and temp folders still there: when this process
 * exits without stop() (a crash, or a worker that is torn down), the
 * children are killed and the folders removed. SIGHUP does not run "exit"
 * handlers by itself, so it cleans up and then re-raises the signal.
 * SIGTERM and SIGINT are left alone: Playwright workers handle both
 * themselves and keep running their tests and afterAll hooks (which call
 * stop()), so killing the server there would leave them talking to a dead
 * one.
 */
const running = new Set<ChildProcess>();
const tempDirs = new Set<string>();
function cleanUpNow(): void {
  for (const c of running) c.kill("SIGKILL");
  running.clear();
  for (const d of tempDirs) rmSync(d, { recursive: true, force: true });
  tempDirs.clear();
}
process.once("exit", cleanUpNow);
process.once("SIGHUP", () => {
  cleanUpNow();
  process.kill(process.pid, "SIGHUP");
});

/** Ends child (SIGTERM, SIGKILL after 15 s) and waits for it. */
async function kill(child: ChildProcess): Promise<void> {
  if (child.exitCode === null && child.signalCode === null) {
    const exited = new Promise<void>((r) => child.once("exit", () => r()));
    child.kill("SIGTERM");
    const timer = setTimeout(() => child.kill("SIGKILL"), 15_000);
    await exited;
    clearTimeout(timer);
  }
  running.delete(child);
}

interface Launched {
  child: ChildProcess;
  port: number;
}

/** Starts bin on fresh port and waits until it answers. */
async function launch(bin: string, tmp: string, configDir: string, mediaDir: string, transcodeDir: string): Promise<Launched> {
  const [port, deadPort] = await Promise.all([freePort(), freePort()]);
  const logPath = join(tmp, "server.log");
  const logFd = openSync(logPath, "w");
  const child = spawn(bin, [], {
    cwd: tmp,
    stdio: ["ignore", logFd, logFd],
    env: {
      PATH: process.env.PATH ?? "",
      HOME: tmp,
      YOMI_CONFIG_DIR: configDir,
      YOMI_MEDIA_DIR: mediaDir,
      YOMI_TRANSCODE_DIR: transcodeDir,
      YOMI_PORT: String(port),
      YOMI_CUSTOM_URL: "https://example.org",
      YOMI_CONNECT_URL: `http://127.0.0.1:${deadPort}`,
    },
  });
  closeSync(logFd);
  running.add(child);
  try {
    await waitForSetup(`http://127.0.0.1:${port}/admin/api/v1`, child, logPath);
  } catch (e) {
    await kill(child);
    throw e;
  }
  return { child, port };
}

/**
 * Builds and starts a fresh server with an empty database. The media folder
 * holds Movies/Tiny (2020).mkv. If a port was taken between picking and
 * binding it, the start is retried once on new ports. Whatever fails, the
 * temp folder and the child do not outlive the call.
 */
export async function startServer(options: StartOptions = {}): Promise<RunningServer> {
  if (!existsSync(adminIndex) || !readFileSync(adminIndex, "utf8").includes("/admin/assets/")) {
    throw new Error("The admin UI has not been built: run `npm run build` in web/admin first (npm run e2e does that).");
  }
  if (options.webApp && (!existsSync(webIndex) || !readFileSync(webIndex, "utf8").includes("/assets/"))) {
    throw new Error("The web version has not been built: run `npm run build` in web/app first (its npm run e2e does that).");
  }
  // realpath: on macOS the temp folder is a symlink, and the server shows real paths.
  const tmp = mkdtempSync(join(realpathSync(tmpdir()), "yomi-e2e-"));
  tempDirs.add(tmp);
  const removeTmp = () => {
    rmSync(tmp, { recursive: true, force: true });
    tempDirs.delete(tmp);
  };
  let launched: Launched;
  let mediaDir: string;
  try {
    const bin = join(tmp, "yomi-server");
    run("go", ["build", "-o", bin, "./cmd/yomi-server"], repoRoot);

    const configDir = join(tmp, "config");
    mediaDir = join(tmp, "media");
    const transcodeDir = join(tmp, "transcode");
    for (const d of [configDir, transcodeDir, join(mediaDir, "Movies")]) mkdirSync(d, { recursive: true });
    makeVideo(join(mediaDir, "Movies", "Tiny (2020).mkv"), tmp);

    try {
      launched = await launch(bin, tmp, configDir, mediaDir, transcodeDir);
    } catch (e) {
      if (!(e instanceof PortInUseError)) throw e;
      launched = await launch(bin, tmp, configDir, mediaDir, transcodeDir);
    }
  } catch (e) {
    removeTmp();
    throw e;
  }
  const { child, port } = launched;
  return {
    adminURL: `http://127.0.0.1:${port}/admin/`,
    adminAPI: `http://127.0.0.1:${port}/admin/api/v1`,
    tvAPI: `http://127.0.0.1:${port}/api/v1`,
    webURL: `http://localhost:${port}/web/`,
    mediaDir,
    stop: async () => {
      await kill(child);
      removeTmp();
    },
  };
}
