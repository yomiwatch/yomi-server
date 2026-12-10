// The admin API client: same origin, cookie session, JSON in and out.
// See the "Admin API" section of docs/api.md for routes and error codes.

/** The base of every admin API path. */
export const apiBase = "/admin/api/v1";

export type Method = "GET" | "POST" | "PUT" | "DELETE";

export interface ApiOptions {
  /** Give up after this many ms with ApiError `timeout` (default 30 s). */
  timeoutMs?: number;
  /**
   * Aborting it stops the call with ApiError `aborted` (e.g. when the page
   * that started a slow call goes away).
   */
  signal?: AbortSignal;
}

/** Default time limit of one API call. */
export const defaultTimeoutMs = 30_000;

/**
 * An error from the admin API (`{error, code}`), or one the client made up:
 * `network_error` (status 0, server unreachable), `timeout` (status 0, no
 * answer within the call's timeout), `aborted` (status 0, stopped through
 * `options.signal`) and `unexpected_response`
 * (a reply that is not the expected JSON, e.g. from a proxy). `message` is
 * the server's English text; show `errorText(err)` from i18n instead.
 */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

/** Converts anything thrown into an ApiError (non-API errors become `internal_error`). */
export function toApiError(e: unknown): ApiError {
  if (e instanceof ApiError) return e;
  const message = e instanceof Error ? e.message : String(e);
  return new ApiError(0, "internal_error", message);
}

type AuthHandler = (err: ApiError) => void;
let authHandler: AuthHandler | undefined;

/**
 * Sets the handler for 401 `admin_unauthorized` (go to the web app's
 * sign-in), 403 `password_change_required` (go to its new-password page)
 * and 403 `admin_required` (signed in without the server admin right).
 * The request still rejects with the ApiError after the handler ran.
 * Pass undefined to remove it.
 */
export function onAuthError(handler: AuthHandler | undefined): void {
  authHandler = handler;
}

/**
 * Asks the user for their password: calls `confirm` with it (POST
 * /confirm-password) until it succeeds, and resolves true; false when
 * cancelled.
 */
export type AskPassword = (confirm: (password: string) => Promise<void>) => Promise<boolean>;
let askPassword: AskPassword | undefined;

/**
 * Sets the handler for 403 `password_confirmation_required` (the setting
 * adminConfirmPassword is on and the password was not confirmed in the last
 * 10 minutes). After it confirmed, the request is sent once more; cancelled,
 * the request rejects with that error. Pass undefined to remove it.
 */
export function onConfirmationRequired(handler: AskPassword | undefined): void {
  askPassword = handler;
}

const confirmPassword = (password: string) => api<void>("POST", "/confirm-password", { password });

type SuccessListener = (method: Method, path: string, data: unknown) => void;
const successListeners: SuccessListener[] = [];

/**
 * Calls `listener` after every successful request with its answer (e.g. to
 * keep a shared copy of what a PUT changed, wherever it was made).
 */
export function onApiSuccess(listener: SuccessListener): void {
  successListeners.push(listener);
}

function isAuthError(err: ApiError): boolean {
  return (
    (err.status === 401 && err.code === "admin_unauthorized") ||
    (err.status === 403 && (err.code === "password_change_required" || err.code === "admin_required"))
  );
}

/**
 * Calls the admin API. `path` is relative to `/admin/api/v1` and may carry a
 * query string (`/folders?path=…`; encode values yourself). `body` is sent as
 * JSON. Every non-GET request carries `Content-Type: application/json`, even
 * without a body (the server answers 415 otherwise). Resolves with the parsed
 * JSON, or `undefined` for 204 / an empty body; rejects with an ApiError.
 * A call that takes longer than `options.timeoutMs` (default 30 s) is
 * aborted with code `timeout`; pass more for slow calls (hardware test).
 * Aborting `options.signal` rejects with code `aborted`. A change that needs
 * the password confirmed first asks for it (onConfirmationRequired) and is
 * then sent again.
 */
export async function api<T>(method: Method, path: string, body?: unknown, options?: ApiOptions): Promise<T> {
  try {
    return await send<T>(method, path, body, options);
  } catch (e) {
    const ask = askPassword;
    if (!(e instanceof ApiError && e.code === "password_confirmation_required") || !ask) throw e;
    if (!(await ask(confirmPassword))) throw e;
    return send<T>(method, path, body, options);
  }
}

async function send<T>(method: Method, path: string, body?: unknown, options?: ApiOptions): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (method !== "GET") headers["Content-Type"] = "application/json";

  const callerSignal = options?.signal;
  const aborted = () => new ApiError(0, "aborted", "the request was cancelled");
  if (callerSignal?.aborted) throw aborted();

  const controller = new AbortController();
  const onCallerAbort = () => controller.abort();
  callerSignal?.addEventListener("abort", onCallerAbort);
  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, options?.timeoutMs ?? defaultTimeoutMs);

  let res: Response;
  let text: string;
  try {
    res = await fetch(apiBase + path, {
      method,
      headers,
      credentials: "same-origin",
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: controller.signal,
    });
    text = res.status === 204 ? "" : await res.text();
  } catch (e) {
    if (timedOut) throw new ApiError(0, "timeout", "the server did not answer in time");
    if (callerSignal?.aborted) throw aborted();
    throw new ApiError(0, "network_error", e instanceof Error ? e.message : "network error");
  } finally {
    clearTimeout(timer);
    callerSignal?.removeEventListener("abort", onCallerAbort);
  }

  let data: unknown;
  if (text !== "") {
    try {
      data = JSON.parse(text);
    } catch {
      throw new ApiError(res.status, "unexpected_response", `unexpected response (HTTP ${res.status})`);
    }
  }

  if (!res.ok) {
    const e = data as { error?: unknown; code?: unknown } | undefined;
    const err =
      e && typeof e.code === "string"
        ? new ApiError(res.status, e.code, typeof e.error === "string" ? e.error : e.code)
        : new ApiError(res.status, "unexpected_response", `unexpected response (HTTP ${res.status})`);
    if (isAuthError(err)) authHandler?.(err);
    throw err;
  }
  for (const l of successListeners) l(method, path, data);
  return data as T;
}
