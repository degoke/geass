import {
  AddonsApi, AuditRecordsApi, BucketsApi, BuildRunnersApi, ConnectionsApi, DatabasesApi, LogicalDatabasesApi, NodesApi, PoolsApi, ProjectTokenApi, ProjectsApi, RegistryApi, ServersApi, TemplatesApi, TokensApi, UsersApi, RootApi,
} from "./api.gen.js";
import { Apps } from "./apps.js";
import { Transport } from "./transport.js";
import type { GeassOptions } from "./transport.js";

/**
 * Talks to a Geass. Use one for the whole program.
 *
 * ```ts
 * const geass = new Geass({ url: "https://geass.example.com", token: process.env.GEASS_TOKEN! });
 * const { project } = await geass.projects.create({ displayName: "Customer 42" });
 * await geass.templates.deploy("n8n", { project, environment: "production" });
 * await geass.projects.deploy(project, { environment: "production" });
 * ```
 */
export class Geass extends RootApi {
  readonly apps: Apps;
  readonly addons: AddonsApi;
  readonly auditRecords: AuditRecordsApi;
  readonly buckets: BucketsApi;
  readonly buildRunners: BuildRunnersApi;
  readonly connections: ConnectionsApi;
  readonly databases: DatabasesApi;
  readonly logicalDatabases: LogicalDatabasesApi;
  readonly nodes: NodesApi;
  readonly pools: PoolsApi;
  readonly projectToken: ProjectTokenApi;
  readonly projects: ProjectsApi;
  readonly registry: RegistryApi;
  readonly servers: ServersApi;
  readonly templates: TemplatesApi;
  readonly tokens: TokensApi;
  readonly users: UsersApi;

  constructor(options: GeassOptions) {
    const transport = new Transport(options);
    super(transport);
    this.apps = new Apps(transport);
    this.addons = new AddonsApi(transport);
    this.auditRecords = new AuditRecordsApi(transport);
    this.buckets = new BucketsApi(transport);
    this.buildRunners = new BuildRunnersApi(transport);
    this.connections = new ConnectionsApi(transport);
    this.databases = new DatabasesApi(transport);
    this.logicalDatabases = new LogicalDatabasesApi(transport);
    this.nodes = new NodesApi(transport);
    this.pools = new PoolsApi(transport);
    this.projectToken = new ProjectTokenApi(transport);
    this.projects = new ProjectsApi(transport);
    this.registry = new RegistryApi(transport);
    this.servers = new ServersApi(transport);
    this.templates = new TemplatesApi(transport);
    this.tokens = new TokensApi(transport);
    this.users = new UsersApi(transport);
  }
}
