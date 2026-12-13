// Low-level calls to the Go API. Every request goes to this app's own origin
// (/api/v1/...), and the Next.js rewrite forwards it to the API, so the
// browser sends the auth cookies as first-party cookies.

export class ApiError extends Error {
  constructor(
    readonly status: number, // 0 = the request never got a response
    readonly code: string, // the API's error.code, e.g. "student_not_found"
    message: string,
    readonly retryAfterSeconds?: number, // from the Retry-After header (429)
  ) {
    super(message);
    this.name = "ApiError";
  }
}

type ErrorBody = { error?: { code?: string; message?: string } };

/**
 * Sends a request and returns the `data` of a successful response.
 * Throws ApiError for error responses and network failures.
 */
export async function apiRequest<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body !== undefined && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }

  let res: Response;
  try {
    res = await fetch(`/api/v1${path}`, { ...init, headers, cache: "no-store" });
  } catch {
    throw new ApiError(0, "network_error", "could not reach the server");
  }

  if (res.status === 204) {
    return undefined as T;
  }
  const body: unknown = await res.json().catch(() => null);

  if (!res.ok) {
    const err = (body as ErrorBody | null)?.error;
    const retryAfter = Number(res.headers.get("Retry-After"));
    throw new ApiError(
      res.status,
      err?.code ?? "unknown_error",
      err?.message ?? res.statusText,
      retryAfter > 0 ? retryAfter : undefined,
    );
  }
  return (body as { data: T }).data;
}
