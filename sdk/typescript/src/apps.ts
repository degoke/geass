import { AppsApi } from "./api.gen.js";
import type { AppStatus, SecretsChange } from "./api.gen.js";
import { seal } from "./seal.js";
import { GeassError, sleep } from "./transport.js";
import type { RequestOptions } from "./transport.js";

/** A deploy ended without a service that works. */
export class DeployFailedError extends Error {
  /** The status that said so. */
  readonly status: AppStatus;

  constructor(name: string, status: AppStatus) {
    super(`The deploy of ${name} failed: ${status.build?.failureReason || status.message || "no reason was given"}`);
    this.name = "DeployFailedError";
    this.status = status;
  }
}

/** What `apps.waitUntilReady` can be told. */
export interface WaitOptions extends RequestOptions {
  /** How many milliseconds to wait at most. The default is 10 minutes. */
  timeout?: number;
  /** The milliseconds between two reads of the status. The default is 3 seconds. */
  interval?: number;
  /** Is told each status, to show progress. */
  onStatus?: (status: AppStatus) => void;
}

/** The calls about services. */
export class Apps extends AppsApi {
  /**
   * Sets a secret variable of a service. It applies at the next deploy. On a hosted Geass, the value is encrypted here, to a
   * key that only your own servers have. Scope: variables:write.
   */
  async setSecret(name: string, key: string, value: string, options?: RequestOptions): Promise<SecretsChange> {
    let publicKey = "";
    try {
      ({ publicKey } = await this.secretsKey(options));
    } catch (error) {
      // A Geass that keeps secrets itself has no such key.
      if (!(error instanceof GeassError && error.isNotFound)) throw error;
    }
    return this.sendSecret(name, { key, value: publicKey ? seal(publicKey, value) : value }, options);
  }

  /** Waits until a service runs what was deployed. Throws a `DeployFailedError` if the deploy failed. Scope: apps:read. */
  async waitUntilReady(name: string, options: WaitOptions = {}): Promise<AppStatus> {
    const end = Date.now() + (options.timeout ?? 600_000);
    for (;;) {
      const status = await this.status(name, options);
      options.onStatus?.(status);
      const build = status.build?.phase ?? "";
      if (status.state === "failed" || build === "Failed") throw new DeployFailedError(name, status);
      if (status.ready && !status.pendingChanges && (build === "" || build === "Succeeded")) return status;
      const interval = options.interval ?? 3000;
      if (Date.now() + interval > end) throw new Error(`${name} is not ready in time (it is ${status.state})`);
      await sleep(interval, options.signal);
    }
  }
}
