// Calling Tendyard's HTTP APIs, the server's and the hub's: the fetch a
// call goes through, the error a refused one throws, what a refusal's body
// says, and a request that sends JSON.

// Fetcher is fetch, or what a test answers in its place.
export type Fetcher = (url: string, init: RequestInit) => Promise<Response>;

// ApiError is a call that was refused (status is its answer's) or not
// answered (status 0): the message says why, in words for people, and
// callers treat some statuses specially (409: the state changed in the
// meantime, 404: it is gone).
export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

// The bodies a refusal comes with: the hub's ({code, message, error};
// older hubs answered {error} on their own routes) and huma's ({title,
// detail} with the fields' errors).
interface ErrorBody {
  error?: string;
  message?: string;
  detail?: string;
  title?: string;
  errors?: {message?: string}[];
}

// refusal reads what a refused answer says of why: the hub's error, or
// huma's detail followed by its fields' errors; undefined when it says
// nothing (no JSON, or none of these).
export async function refusal(response: Response): Promise<string | undefined> {
  const body = (await response.json().catch(() => null)) as ErrorBody | null;
  if (!body || typeof body !== "object") return undefined;
  const details = Array.isArray(body.errors) ? body.errors.map((item) => item?.message).filter(Boolean).join(", ") : "";
  const main = body.error || body.message || body.detail;
  if (main) return details ? `${main}: ${details}` : main;
  return details || body.title || undefined;
}

// Words for a call that failed: unanswered when nothing answered, and
// refused for a refusal whose body doesn't say why.
export interface CallWords {
  unanswered: string;
  refused: (status: number) => string;
}

// call calls url and returns the answer when it is ok; otherwise it throws
// ApiError with what the answer said, or words.
export async function call(fetcher: Fetcher, url: string, init: RequestInit, words: CallWords): Promise<Response> {
  let response: Response;
  try {
    response = await fetcher(url, init);
  } catch {
    throw new ApiError(words.unanswered, 0);
  }
  if (response.ok) return response;
  throw new ApiError((await refusal(response)) || words.refused(response.status), response.status);
}

// jsonInit is a request with method that sends body as JSON.
export function jsonInit(method: string, body: unknown): RequestInit {
  return {method, headers: {"Content-Type": "application/json"}, body: JSON.stringify(body)};
}
