package dashboard

import (
	"net/http"
	"reflect"

	"github.com/degoke/geass/pkg/apitokens"
	"github.com/degoke/geass/pkg/audit"
	"github.com/degoke/geass/pkg/projectbundle"
	"github.com/degoke/geass/pkg/templates"
)

// v1Contract is the part of an operation that programs are built against: the scope a token needs, the query it takes,
// and the shape it answers with.
type v1Contract struct {
	// Scope is what a scoped token has to hold. anyToken is an operation that every token may call, and noScopedToken one
	// that no scoped token may.
	Scope string
	// Reply is a value of the type the operation answers with. A stream's is the type of one event.
	Reply any
	// Status is the status of a success, when it is not 200.
	Status int
	// File is the media type of an operation that answers with a file and not with JSON.
	File  string
	Query []v1Field
	// WholeProject says the operation acts on a project as a whole, so a token that is limited to one environment of the
	// project may not call it.
	WholeProject bool
	// FieldScopes are fields of the body that need another scope as well, such as a deploy asked for in an update.
	FieldScopes map[string]string
	// OpenBody says the body takes more fields than the description lists, such as a cloud's own credentials.
	OpenBody bool
}

const (
	anyToken      = "*"
	noScopedToken = "-"
)

var (
	queryProject     = v1Field{formProject, jsonString, "Only what is in this project", false}
	queryEnvironment = v1Field{formEnvironment, jsonString, "Only what is in this environment", false}
	queryWindow      = v1Field{"window", jsonString, "15m, 1h, 6h or 24h (default 1h)", false}
	queryReveal      = v1Field{"reveal", jsonBoolean, "true to have the password and the URI too. The request is logged", false}
	queryLines       = []v1Field{
		{"tail", jsonInteger, "The number of lines", false},
		{"since", jsonString, "How far back, such as 15m or 24h", false},
		{"level", jsonString, "error, warn, info or debug", false},
		{"q", jsonString, "Only lines that have this text", false},
		{"previous", jsonBoolean, "true for the lines from before the last restart too", false},
	}
	queryService    = v1Field{"service", jsonString, "Only this service", false}
	queryLogs       = append([]v1Field{queryEnvironment, queryService}, queryLines...)
	queryPlacement  = []v1Field{queryProject, queryEnvironment}
	alsoDeploys     = map[string]string{formDeploy: apitokens.AppsDeploy}
	projectMetrics  = []v1Field{queryWindow, queryEnvironment}
	resourceMetrics = []v1Field{queryWindow}
	queryAudit      = []v1Field{
		{"from", jsonString, "The time of the oldest record, such as 2026-01-31T15:04:05Z", false},
		{"to", jsonString, "The time of the newest record", false},
		{"actor", jsonString, "A part of the person's email or of the token's name", false},
		{"action", jsonString, "One action, such as apps.deploy, or apps for every action on apps", false},
		queryProject,
		{"result", jsonString, "succeeded, failed or refused", false},
	}
)

// v1AuditPage is one page of the audit log.
type v1AuditPage struct {
	Items  []audit.Record `json:"items"`
	Cursor string         `json:"cursor" doc:"Send it to get the next page. Empty on the last page"`
}

// v1ImportReply is what an import answers: the plan alone when it was a dry run, and otherwise what was made.
type v1ImportReply struct {
	DryRun    bool                     `json:"dryRun"`
	OK        bool                     `json:"ok,omitempty" doc:"For a dry run: whether nothing stands in the way"`
	Plan      *projectbundle.Plan      `json:"plan,omitempty" doc:"For a dry run: what would be made"`
	Project   *importedProject         `json:"project,omitempty"`
	Created   []importedResource       `json:"created,omitempty"`
	Warnings  []projectbundle.Finding  `json:"warnings,omitempty"`
	ToReenter []projectbundle.Item     `json:"toReenter,omitempty" doc:"What to enter again, such as secret values"`
	NotMoved  []projectbundle.Item     `json:"notMoved,omitempty"`
	Data      []projectbundle.DataNote `json:"data,omitempty"`
	Next      []string                 `json:"next,omitempty"`
}

// v1InventoryServer is a server of yours that a pool can join.
type v1InventoryServer struct {
	Name         string `json:"name"`
	Address      string `json:"address"`
	SSHUser      string `json:"sshUser"`
	SSHPort      int32  `json:"sshPort,omitempty"`
	SSHKeySecret string `json:"sshKeySecret,omitempty"`
}

// v1FieldTypes are the fields of a request whose value is more than text, a number or a list of text.
var v1FieldTypes = map[string]reflect.Type{
	"functionTriggers": reflect.TypeFor[[]v1FunctionTrigger](),
	"inventory":        reflect.TypeFor[[]v1InventoryServer](),
	formPoolSettings:   reflect.TypeFor[map[string]string](),
}

func v1OperationKey(method, path string) string { return method + " " + path }

func (o v1Operation) contract() v1Contract { return v1Contracts[v1OperationKey(o.Method, o.Path)] }

// v1Contracts has every operation of v1Operations, which a test checks.
var v1Contracts = map[string]v1Contract{
	"GET /version":                       {Scope: anyToken, Reply: v1VersionReply{}},
	"GET /me":                            {Scope: anyToken, Reply: v1Identity{}},
	"GET /openapi.json":                  {Scope: anyToken, Reply: v1Free{}},
	"GET /events":                        {Scope: apitokens.EventsRead, Reply: DashboardStreamEvent{}},
	"GET /usage":                         {Scope: apitokens.UsageRead, Reply: usageReport{}},
	"GET /settings/addons":               {Scope: apitokens.SettingsRead, Reply: addonSettings{}},
	"POST /settings/addons/{name}/save":  {Scope: apitokens.SettingsWrite, Reply: v1Done{}},
	"POST /settings/addons/{name}/retry": {Scope: apitokens.SettingsWrite, Reply: v1Done{}},
	"GET /settings/registry":             {Scope: apitokens.SettingsRead, Reply: v1Registry{}},
	"POST /settings/registry/save":       {Scope: apitokens.SettingsWrite, Reply: v1Done{}},
	"POST /settings/registry/clear":      {Scope: apitokens.SettingsWrite, Reply: v1Done{}},
	"POST /auth/device":                  {Scope: anyToken, Reply: v1DeviceStart{}},
	"POST /auth/token":                   {Scope: anyToken, Reply: v1DeviceToken{}},
	"GET /auth/device/{code}":            {Scope: noScopedToken, Reply: v1DeviceRequest{}},
	"POST /auth/device/approve":          {Scope: noScopedToken, Reply: v1DeviceApproval{}},
	"GET /tokens":                        {Scope: noScopedToken, Reply: v1Items[apiTokenView]{}},
	"POST /tokens":                       {Scope: noScopedToken, Reply: v1NewToken{}},
	"DELETE /tokens/{id}":                {Scope: noScopedToken, Reply: v1Done{}},
	"GET /users":                         {Scope: apitokens.UsersRead, Reply: v1Users{}},
	"POST /users":                        {Scope: apitokens.UsersWrite, Reply: v1UserChange{}},
	"POST /users/{name}/role":            {Scope: apitokens.UsersWrite, Reply: v1UserChange{}},
	"POST /users/{name}/password":        {Scope: apitokens.UsersWrite, Reply: v1UserChange{}},
	"DELETE /users/{name}":               {Scope: apitokens.UsersWrite, Reply: v1UserChange{}},
	"POST /users/sign-out-all":           {Scope: apitokens.UsersWrite, Reply: v1Done{}},
	"GET /audit-records": {Scope: noScopedToken, Reply: v1AuditPage{}, Query: append([]v1Field{
		{"limit", jsonInteger, "The number of records, 1 to 500 (default 100)", false},
		{"cursor", jsonString, "The cursor of the page before", false},
	}, queryAudit...)},
	"GET /audit-records/export": {Scope: noScopedToken, Reply: v1Free{}, File: "text/csv", Query: append([]v1Field{
		{"format", jsonString, "csv or jsonl (default csv)", false},
	}, queryAudit...)},
	"GET /projects":                        {Scope: apitokens.ProjectsRead, Reply: v1Items[v1Project]{}},
	"POST /projects":                       {Scope: apitokens.ProjectsWrite, Reply: v1ProjectCreated{}, Status: http.StatusCreated},
	"GET /projects/{name}":                 {Scope: apitokens.ProjectsRead, Reply: v1ProjectDetail{}},
	"PATCH /projects/{name}":               {Scope: apitokens.ProjectsWrite, Reply: v1Done{}, WholeProject: true},
	"DELETE /projects/{name}":              {Scope: apitokens.ProjectsWrite, Reply: v1Done{}, WholeProject: true},
	"POST /projects/{name}/deploy":         {Scope: apitokens.ProjectsDeploy, Reply: v1DeployedCount{}},
	"POST /projects/{name}/environments":   {Scope: apitokens.ProjectsWrite, Reply: v1Done{}, WholeProject: true},
	"POST /projects/{name}/compliance":     {Scope: apitokens.ProjectsWrite, Reply: v1Done{}, WholeProject: true},
	"GET /projects/{name}/compliance":      {Scope: apitokens.ProjectsRead, Reply: v1Compliance{}, WholeProject: true},
	"GET /projects/{name}/network":         {Scope: apitokens.ProjectsRead, Reply: v1ProjectNetwork{}, WholeProject: true},
	"POST /projects/{name}/network":        {Scope: apitokens.ProjectsWrite, Reply: v1Done{}, WholeProject: true},
	"GET /projects/{name}/quota":           {Scope: apitokens.ProjectsRead, Reply: v1ProjectQuota{}, WholeProject: true},
	"POST /projects/{name}/quota":          {Scope: apitokens.ProjectsWrite, Reply: v1Done{}, WholeProject: true},
	"POST /projects/{name}/variables/save": {Scope: apitokens.VariablesWrite, Reply: v1Done{}},
	"POST /projects/{name}/export": {Scope: apitokens.ProjectsWrite, Reply: projectbundle.Manifest{}, WholeProject: true,
		Query: []v1Field{{"summary", jsonBoolean, "true for the manifest alone, as JSON", false}}},
	"POST /projects/import": {Scope: apitokens.ProjectsWrite, Reply: v1ImportReply{}, Query: []v1Field{
		{importQueryDryRun, jsonBoolean, "Only say what would be made", false},
		{pathNameParam, jsonString, "The new project's name", false},
		{formRegion, jsonString, "The region of the new project", false},
		{"keepProjectId", jsonBoolean, "Make the project under the ID it had", false},
	}},
	"POST /projects/{name}/github/install": {Scope: apitokens.ProjectsWrite, Reply: v1InstallURL{}, WholeProject: true},
	"GET /projects/{name}/metrics":         {Scope: apitokens.ProjectsRead, Reply: v1Metrics{}, Query: projectMetrics},
	"GET /projects/{name}/logs":            {Scope: apitokens.LogsRead, Reply: v1Logs{}, Query: queryLogs},
	"GET /projects/{name}/logs/stream":     {Scope: apitokens.LogsRead, Reply: logLine{}, Query: queryLogs},
	"GET /projects/{name}/logs/history": {Scope: apitokens.LogsRead, Reply: v1LogHistory{}, Query: []v1Field{
		queryEnvironment, queryService,
		{"since", jsonString, "How far back, such as 1h or 168h", false},
		{"limit", jsonInteger, "The most lines", false},
		{"level", jsonString, "error, warn, info or debug", false},
		{"q", jsonString, "Only lines that have this text", false},
	}},

	"GET /apps":                              {Scope: apitokens.AppsRead, Reply: v1Items[v1App]{}, Query: queryPlacement},
	"POST /apps":                             {Scope: apitokens.AppsWrite, Reply: v1Created{}, FieldScopes: alsoDeploys},
	"GET /apps/{name}":                       {Scope: apitokens.AppsRead, Reply: v1AppDetail{}},
	"PATCH /apps/{name}":                     {Scope: apitokens.AppsWrite, Reply: v1AppChange{}, FieldScopes: alsoDeploys},
	"DELETE /apps/{name}":                    {Scope: apitokens.AppsWrite, Reply: v1Done{}},
	"GET /apps/{name}/status":                {Scope: apitokens.AppsRead, Reply: v1AppStatusReply{}},
	"GET /apps/{name}/deployments":           {Scope: apitokens.AppsRead, Reply: v1Items[v1Deployment]{}},
	"GET /apps/{name}/deployments/{id}/logs": {Scope: apitokens.LogsRead, Reply: v1DeploymentLogs{}},
	"POST /apps/{name}/deploy":               {Scope: apitokens.AppsDeploy, Reply: v1AppChange{}},
	"POST /apps/{name}/scale":                {Scope: apitokens.AppsDeploy, Reply: v1Done{}},
	"POST /apps/{name}/rollback":             {Scope: apitokens.AppsDeploy, Reply: v1Done{}},
	"POST /apps/{name}/build":                {Scope: apitokens.AppsDeploy, Reply: v1Done{}},
	"POST /apps/{name}/build/cancel":         {Scope: apitokens.AppsDeploy, Reply: v1Done{}},
	"POST /apps/{name}/retry-provision":      {Scope: apitokens.AppsDeploy, Reply: v1Done{}},
	"POST /apps/{name}/config/set":           {Scope: apitokens.VariablesWrite, Reply: v1ConfigChange{}},
	"POST /apps/{name}/config/delete":        {Scope: apitokens.VariablesWrite, Reply: v1ConfigChange{}},
	"GET /secrets/key":                       {Scope: apitokens.VariablesWrite, Reply: v1SecretsKey{}},
	"POST /apps/{name}/secrets/set":          {Scope: apitokens.VariablesWrite, Reply: v1SecretsChange{}},
	"POST /apps/{name}/secrets/delete":       {Scope: apitokens.VariablesWrite, Reply: v1SecretsChange{}},
	"GET /apps/{name}/variables":             {Scope: apitokens.VariablesRead, Reply: v1Variables{}},
	"GET /apps/{name}/logs":                  {Scope: apitokens.LogsRead, Reply: v1Logs{}, Query: queryLines},
	"GET /apps/{name}/logs/stream":           {Scope: apitokens.LogsRead, Reply: logLine{}, Query: queryLines},
	"GET /apps/{name}/runtime":               {Scope: apitokens.AppsRead, Reply: v1Runtime{}},
	"GET /apps/{name}/events":                {Scope: apitokens.AppsRead, Reply: v1Items[resourceEvent]{}},
	"GET /apps/{name}/runs":                  {Scope: apitokens.AppsRead, Reply: v1Items[resourceRun]{}},
	"GET /apps/{name}/runs/{run}/logs":       {Scope: apitokens.LogsRead, Reply: v1RunLogs{}},
	"GET /apps/{name}/metrics":               {Scope: apitokens.AppsRead, Reply: v1Metrics{}, Query: resourceMetrics},

	"GET /databases":                        {Scope: apitokens.DatabasesRead, Reply: v1Items[v1Database]{}, Query: queryPlacement},
	"POST /databases":                       {Scope: apitokens.DatabasesWrite, Reply: v1Created{}},
	"GET /databases/{name}":                 {Scope: apitokens.DatabasesRead, Reply: v1DatabaseDetail{}},
	"PATCH /databases/{name}":               {Scope: apitokens.DatabasesWrite, Reply: v1SettingsChange{}},
	"DELETE /databases/{name}":              {Scope: apitokens.DatabasesWrite, Reply: v1Done{}},
	"POST /databases/{name}/deploy":         {Scope: apitokens.DatabasesWrite, Reply: v1Done{}},
	"GET /databases/{name}/connection":      {Scope: apitokens.DatabasesConnect, Reply: v1ConnectionDetails{}, Query: []v1Field{queryReveal}},
	"GET /databases/{name}/metrics":         {Scope: apitokens.DatabasesRead, Reply: v1Metrics{}, Query: resourceMetrics},
	"GET /databases/{name}/events":          {Scope: apitokens.DatabasesRead, Reply: v1Items[resourceEvent]{}},
	"GET /databases/{name}/runs":            {Scope: apitokens.DatabasesRead, Reply: v1Items[resourceRun]{}},
	"GET /databases/{name}/runs/{run}/logs": {Scope: apitokens.LogsRead, Reply: v1RunLogs{}},
	"POST /databases/restore":               {Scope: apitokens.DatabasesWrite, Reply: v1Created{}},

	"GET /logical-databases":                        {Scope: apitokens.DatabasesRead, Reply: v1Items[v1LogicalDatabase]{}, Query: queryPlacement},
	"POST /logical-databases":                       {Scope: apitokens.DatabasesWrite, Reply: v1Created{}},
	"GET /logical-databases/{name}":                 {Scope: apitokens.DatabasesRead, Reply: v1LogicalDatabaseDetail{}},
	"DELETE /logical-databases/{name}":              {Scope: apitokens.DatabasesWrite, Reply: v1Done{}},
	"GET /logical-databases/{name}/connection":      {Scope: apitokens.DatabasesConnect, Reply: v1ConnectionDetails{}, Query: []v1Field{queryReveal}},
	"GET /logical-databases/{name}/events":          {Scope: apitokens.DatabasesRead, Reply: v1Items[resourceEvent]{}},
	"GET /logical-databases/{name}/runs":            {Scope: apitokens.DatabasesRead, Reply: v1Items[resourceRun]{}},
	"GET /logical-databases/{name}/runs/{run}/logs": {Scope: apitokens.LogsRead, Reply: v1RunLogs{}},

	"GET /object-stores":                {Scope: apitokens.BucketsRead, Reply: v1Items[v1Bucket]{}, Query: queryPlacement},
	"POST /object-stores":               {Scope: apitokens.BucketsWrite, Reply: v1Created{}},
	"GET /object-stores/{name}":         {Scope: apitokens.BucketsRead, Reply: v1BucketDetail{}},
	"PATCH /object-stores/{name}":       {Scope: apitokens.BucketsWrite, Reply: v1SettingsChange{}},
	"POST /object-stores/{name}/deploy": {Scope: apitokens.BucketsWrite, Reply: v1Done{}},
	"GET /object-stores/{name}/events":  {Scope: apitokens.BucketsRead, Reply: v1Items[resourceEvent]{}},
	"DELETE /object-stores/{name}":      {Scope: apitokens.BucketsWrite, Reply: v1Done{}},

	"GET /nodes":                   {Scope: apitokens.NodesRead, Reply: v1Items[v1Node]{}},
	"POST /nodes/{name}/placement": {Scope: apitokens.NodesWrite, Reply: v1Placement{}},
	"POST /nodes/{name}/cordon":    {Scope: apitokens.NodesWrite, Reply: v1NodeCordon{}},
	"POST /nodes/{name}/uncordon":  {Scope: apitokens.NodesWrite, Reply: v1NodeCordon{}},
	"GET /cluster/metrics":         {Scope: apitokens.NodesRead, Reply: v1Metrics{}, Query: resourceMetrics},
	"GET /operator/metrics":        {Scope: apitokens.NodesRead, Reply: v1Metrics{}, Query: resourceMetrics},
	"GET /compute/providers":       {Scope: apitokens.ComputeRead, Reply: v1Items[v1Provider]{}},
	"GET /compute/sizes": {Scope: apitokens.ComputeRead, Reply: v1Items[v1MachineSize]{}, Query: []v1Field{
		{"connection", jsonString, "The connection to the cloud", true}, {formRegion, jsonString, "The cloud's region", false},
	}},
	"GET /connections":                {Scope: apitokens.ComputeRead, Reply: v1Items[v1Connection]{}},
	"POST /connections":               {Scope: apitokens.ComputeWrite, Reply: v1Named{}, OpenBody: true},
	"GET /connections/{name}":         {Scope: apitokens.ComputeRead, Reply: v1Connection{}},
	"PATCH /connections/{name}":       {Scope: apitokens.ComputeWrite, Reply: v1Done{}, OpenBody: true},
	"DELETE /connections/{name}":      {Scope: apitokens.ComputeWrite, Reply: v1Done{}},
	"POST /connections/{name}/verify": {Scope: apitokens.ComputeWrite, Reply: v1Done{}},
	"GET /build-runners": {Scope: apitokens.ProjectsRead, Reply: v1BuildRunners{}, Query: []v1Field{
		{formProject, jsonString, "Show what this project may use", false}, {jsonOrg, jsonString, "For the platform's administrators: show what is selected for this organization", false},
	}},
	"POST /build-runners":             {Scope: apitokens.ProjectsWrite, Reply: v1Named{}},
	"POST /build-runners/default":     {Scope: apitokens.ProjectsWrite, Reply: v1Done{}},
	"GET /build-runners/{name}":       {Scope: apitokens.ProjectsRead, Reply: v1BuildRunner{}},
	"PATCH /build-runners/{name}":     {Scope: apitokens.ProjectsWrite, Reply: v1Done{}},
	"DELETE /build-runners/{name}":    {Scope: apitokens.ProjectsWrite, Reply: v1Done{}},
	"POST /build-runners/{name}/test": {Scope: apitokens.ProjectsWrite, Reply: v1Done{}},
	"GET /pools":                      {Scope: apitokens.ComputeRead, Reply: v1Items[v1Pool]{}},
	"POST /pools":                     {Scope: apitokens.ComputeWrite, Reply: v1Named{}},
	"GET /pools/{name}":               {Scope: apitokens.ComputeRead, Reply: v1Pool{}},
	"PATCH /pools/{name}":             {Scope: apitokens.ComputeWrite, Reply: v1Named{}, OpenBody: true},
	"DELETE /pools/{name}":            {Scope: apitokens.ComputeWrite, Reply: v1Named{}},
	"POST /pools/{name}/resume":       {Scope: apitokens.ComputeWrite, Reply: v1Named{}},
	"POST /servers":                   {Scope: apitokens.ComputeWrite, Reply: v1Named{}},
	"GET /servers":                    {Scope: apitokens.ComputeRead, Reply: v1Items[serverView]{}},
	"POST /servers/{name}/retry":      {Scope: apitokens.ComputeWrite, Reply: v1Named{}},
	"POST /servers/{name}/host-keys":  {Scope: apitokens.ComputeWrite, Reply: v1ServerRetry{}},
	"DELETE /servers/{name}":          {Scope: apitokens.ComputeWrite, Reply: v1ServerRemoved{}},

	"GET /templates":              {Scope: apitokens.TemplatesRead, Reply: v1Items[templates.Template]{}},
	"POST /templates":             {Scope: apitokens.TemplatesWrite, Reply: v1TemplateSaved{}},
	"DELETE /templates/{id}":      {Scope: apitokens.TemplatesWrite, Reply: v1Done{}},
	"POST /templates/{id}/deploy": {Scope: apitokens.TemplatesDeploy, Reply: v1TemplateDeployed{}},
	"GET /token/services":         {Scope: noScopedToken, Reply: v1TokenServices{}},
	"POST /token/deploy":          {Scope: noScopedToken, Reply: v1DeployedCount{}},
}
