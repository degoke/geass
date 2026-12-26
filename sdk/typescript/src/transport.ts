/** What a client is made with. */
export interface GeassOptions {
  /** The address of the dashboard, such as https://geass.example.com. */
  url: string;
  /** An API token. Make one in the dashboard, in Settings > Tokens, with only the scopes that the program needs. */
  token: string;
  /** The organization to act in, for a person who is in more than one. A token has its own. */
  organization?: string;
  /** How many milliseconds a request can take. The default is one minute. */
  timeout?: number;
  /** How many times a request that failed for the moment is sent again. The default is 2. */
  retries?: number;
  /** What sends the requests, instead of the global fetch. */
  fetch?: typeof fetch;
}

/** What one call can be told. */
export interface RequestOptions {
  /** Ends the request, or the stream. */
  signal?: AbortSignal;
}

/** What the API answers when it refuses a request. */
export class GeassError extends Error {
  /** The HTTP status. */
  readonly status: number;
  /** The reason for a program, such as `not_found` or `missing_scope`. */
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message || `The API answered ${status}`);
    this.name = "GeassError";
    this.status = status;
    this.code = code;
  }

  /** The thing does not exist, or the token cannot see it. */
  get isNotFound(): boolean { return this.status === 404; }
  /** The token cannot do this. */
  get isForbidden(): boolean { return this.status === 403; }
  /** The token is wrong, revoked or expired. */
  get isUnauthorized(): boolean { return this.status === 401; }
}

interface Parts {
  query?: object;
  body?: object;
}

export const SDK_VERSION = "0.0.0-dev";

const MAX_RETRY_WAIT = 30_000;

export const sleep = (ms: number, signal?: AbortSignal): Promise<void> =>
  new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(signal.reason);
    const stop = () => { clearTimeout(timer); reject(signal?.reason); };
    const timer = setTimeout(() => { signal?.removeEventListener("abort", stop); resolve(); }, ms);
    signal?.addEventListener("abort", stop, { once: true });
  });

function isLocal(host: string): boolean {
  return host === "localhost" || host.endsWith(".localhost") || host === "127.0.0.1" || host === "[::1]";
}

/** Sends the requests. */
export class Transport {
  readonly #base: string;
  readonly #token: string;
  readonly #organization?: string;
  readonly #timeout: number;
  readonly #retries: number;
  readonly #fetch: typeof fetch;

  constructor(options: GeassOptions) {
    const scope = globalThis as { window?: unknown; document?: unknown };
    if (scope.window !== undefined && scope.document !== undefined) {
      throw new Error("Use @geass/sdk on a server only: in a browser, everyone who opens the page can read the token.");
    }
    let url: URL;
    try {
      url = new URL(options.url);
    } catch {
      throw new TypeError(`"${options.url}" is not the address of a dashboard, such as https://geass.example.com`);
    }
    if (url.protocol !== "https:" && !(url.protocol === "http:" && isLocal(url.hostname))) {
      throw new TypeError("The address must start with https://, or the token is sent in the clear.");
    }
    if (!options.token?.trim()) throw new TypeError("A token is needed: make one in the dashboard, in Settings > Tokens.");
    this.#base = `${url.origin}${url.pathname.replace(/\/+$/, "").replace(/\/api\/v1$/, "")}/api/v1`;
    this.#token = options.token.trim();
    this.#organization = options.organization;
    this.#timeout = options.timeout ?? 60_000;
    this.#retries = Math.max(options.retries ?? 2, 0);
    this.#fetch = options.fetch ?? globalThis.fetch;
  }

  async request<T>(method: string, path: string, parts: Parts, options: RequestOptions = {}): Promise<T> {
    const text = await this.#send(method, path, parts, "application/json", options.signal, (response) => response.text());
    return (text.trim() ? JSON.parse(text) : {}) as T;
  }

  async *stream<T>(path: string, parts: Parts, options: RequestOptions = {}): AsyncGenerator<T, void, undefined> {
    // Leaving the loop ends the request too.
    const ended = new AbortController();
    const stop = () => ended.abort(options.signal?.reason);
    if (options.signal?.aborted) stop();
    options.signal?.addEventListener("abort", stop, { once: true });
    try {
      const body = await this.#send("GET", path, parts, "text/event-stream", ended.signal, async (response) => response.body, false);
      if (!body) return;
      const decoder = new TextDecoder();
      let rest = "";
      for await (const chunk of body as unknown as AsyncIterable<Uint8Array>) {
        const lines = (rest + decoder.decode(chunk, { stream: true })).split("\n");
        rest = lines.pop() ?? "";
        for (const line of lines) {
          if (line.startsWith("data:")) yield JSON.parse(line.slice(5)) as T;
        }
      }
    } finally {
      options.signal?.removeEventListener("abort", stop);
      ended.abort();
    }
  }

  async #send<R>(method: string, path: string, parts: Parts, accept: string, signal: AbortSignal | undefined, read: (response: Response) => Promise<R>, limited = true): Promise<R> {
    const url = new URL(this.#base + path);
    for (const [name, value] of Object.entries(parts.query ?? {})) {
      if (value !== undefined && value !== null) url.searchParams.set(name, String(value));
    }
    const headers: Record<string, string> = {
      Accept: accept,
      Authorization: `Bearer ${this.#token}`,
      "User-Agent": `geass-typescript/${SDK_VERSION}`,
    };
    if (this.#organization) headers["X-Geass-Organization"] = this.#organization;
    if (parts.body) headers["Content-Type"] = "application/json";
    const body = parts.body ? JSON.stringify(parts.body) : undefined;

    for (let attempt = 0; ; attempt++) {
      const expired = new AbortController();
      const stop = () => expired.abort(signal?.reason);
      if (signal?.aborted) stop();
      signal?.addEventListener("abort", stop, { once: true });
      const timer = limited ? setTimeout(() => expired.abort(new Error(`No answer in ${this.#timeout} ms`)), this.#timeout) : undefined;
      let wait = 250 * 2 ** Math.min(attempt, 5) * (1 + Math.random());
      let again = attempt < this.#retries;
      let problem: unknown;
      let streaming = false;
      try {
        const response = await this.#fetch(url, { method, headers, body, signal: expired.signal });
        if (response.ok) {
          const answer = await read(response);
          streaming = !limited;
          return answer;
        }
        problem = await readError(response);
        again &&= canRetry(method, response.status);
        const after = Number(response.headers.get("Retry-After") ?? NaN);
        if (after >= 0) wait = after * 1000;
      } catch (error) {
        problem = expired.signal.aborted ? expired.signal.reason : error;
        again &&= method === "GET";
      } finally {
        clearTimeout(timer);
        // A stream that is open still needs to hear that the caller ends it.
        if (!streaming) signal?.removeEventListener("abort", stop);
      }
      if (!again || wait > MAX_RETRY_WAIT || signal?.aborted) throw problem;
      await sleep(wait, signal);
    }
  }
}

/**
 * Whether sending the same request again is safe. A write that was turned away for coming too often did nothing. After any
 * other failure of a write, nobody knows, and a second one could make a second project.
 */
function canRetry(method: string, status: number): boolean {
  if (status === 429) return true;
  return method === "GET" && (status === 502 || status === 503 || status === 504);
}

async function readError(response: Response): Promise<GeassError> {
  try {
    const answer = (await response.json()) as { error?: string; code?: string };
    return new GeassError(response.status, answer.code ?? "", answer.error ?? "");
  } catch {
    // What is not JSON is not from Geass: it is from something in between, and its page is no message.
    return new GeassError(response.status, "", "");
  }
}
