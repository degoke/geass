package dashboard

import (
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/templates"
)

// The shapes the v1 API answers with. They are a promise to the programs that read them: a field here is not removed,
// renamed or given another type except in a release that may break (docs/api-stability.md). What the cluster stores can
// change freely, because none of it is sent as it is: v1ProjectReply rebuilds every answer from the type its operation
// declares, and the views below take from a stored object only what is public.

type (
	v1Items[T any] struct {
		Items []T `json:"items"`
	}

	v1Done struct {
		OK      bool   `json:"ok"`
		Warning string `json:"warning,omitempty" doc:"Something to know about, although the change was made"`
	}

	v1VersionReply struct {
		API     string `json:"api" doc:"The version of the API, v1"`
		Name    string `json:"name"`
		Release string `json:"release" doc:"The Geass release that answers"`
	}

	v1Identity struct {
		Username         string     `json:"username"`
		Role             string     `json:"role"`
		CanMutate        bool       `json:"canMutate" doc:"Whether the caller can change anything"`
		CanReadSensitive bool       `json:"canReadSensitive" doc:"Whether the caller can read logs and the names of variables"`
		Authentication   string     `json:"authentication" doc:"session, token or oidc"`
		PlatformAdmin    bool       `json:"platformAdmin,omitempty"`
		Org              string     `json:"org,omitempty"`
		OrgName          string     `json:"orgName,omitempty"`
		Workspace        string     `json:"workspace,omitempty"`
		WorkspaceName    string     `json:"workspaceName,omitempty"`
		Scope            string     `json:"scope,omitempty" doc:"The kind of token: workspace or project"`
		Scopes           []string   `json:"scopes,omitempty" doc:"What a scoped token can do. Left out for a token without scopes"`
		Projects         []string   `json:"projects,omitempty" doc:"The projects a scoped token is limited to, each project or project/environment"`
		OnlyCreated      bool       `json:"onlyCreated,omitempty" doc:"Whether a scoped token reaches the projects it made"`
		Project          string     `json:"project,omitempty"`
		Environment      string     `json:"environment,omitempty"`
		ExpiresAt        *time.Time `json:"expiresAt,omitempty"`
	}

	v1Registry struct {
		Repository string `json:"repository"`
		Configured bool   `json:"configured"`
		HasLogin   bool   `json:"hasLogin"`
	}

	v1DeviceStart struct {
		DeviceCode              string          `json:"deviceCode,omitempty"`
		UserCode                string          `json:"userCode,omitempty"`
		VerificationURI         string          `json:"verificationUri,omitempty"`
		VerificationURIComplete string          `json:"verificationUriComplete,omitempty"`
		ExpiresIn               int             `json:"expiresIn,omitempty" doc:"Seconds"`
		Interval                int             `json:"interval,omitempty" doc:"Seconds to wait between two polls"`
		Provider                *deviceProvider `json:"provider,omitempty" doc:"Where to sign in instead, on hosted Geass"`
	}

	deviceProvider struct {
		Issuer              string `json:"issuer"`
		ClientID            string `json:"clientId"`
		Resource            string `json:"resource"`
		DeviceAuthorization string `json:"deviceAuthorizationEndpoint"`
		Token               string `json:"tokenEndpoint"`
	}

	v1DeviceToken struct {
		Token      string     `json:"token"`
		TokenType  string     `json:"tokenType"`
		Role       string     `json:"role"`
		ApprovedBy string     `json:"approvedBy"`
		ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	}

	v1DeviceRequest struct {
		UserCode   string `json:"userCode"`
		ClientName string `json:"clientName"`
		Status     string `json:"status"`
		ExpiresIn  int    `json:"expiresIn" doc:"Seconds"`
	}

	v1DeviceApproval struct {
		OK     bool          `json:"ok"`
		Denied bool          `json:"denied,omitempty"`
		Item   *apiTokenView `json:"item,omitempty"`
	}

	v1NewToken struct {
		OK    bool         `json:"ok"`
		Token string       `json:"token" doc:"The token. It is shown only this once"`
		Item  apiTokenView `json:"item"`
	}

	v1Users struct {
		Items             []dashboardUserView `json:"items"`
		IdentityProvider  bool                `json:"identityProvider"`
		SessionKeyFromEnv bool                `json:"sessionKeyFromEnv"`
	}

	v1UserChange struct {
		OK       bool   `json:"ok"`
		Username string `json:"username,omitempty"`
		Role     string `json:"role,omitempty"`
		Password string `json:"password,omitempty" doc:"The password Geass made up. It is shown only this once"`
	}
)

// ---- resources ----

type (
	// v1ResourceBase is what every kind of resource has. The kinds below add their details.
	v1ResourceBase struct {
		Kind           string    `json:"kind"`
		Name           string    `json:"name" doc:"The ID to use in a path"`
		DisplayName    string    `json:"displayName,omitempty"`
		Project        string    `json:"project,omitempty"`
		Environment    string    `json:"environment,omitempty"`
		State          string    `json:"state" doc:"ready, pending, failed, draft or deleting"`
		Message        string    `json:"message,omitempty"`
		URL            string    `json:"url,omitempty"`
		PendingChanges int       `json:"pendingChanges,omitempty"`
		CreatedAt      time.Time `json:"createdAt"`
	}

	v1Project struct {
		v1ResourceBase
		Details v1ProjectDetails `json:"details"`
	}
	v1ProjectDetails struct {
		Environments []string `json:"environments"`
		Region       string   `json:"region,omitempty"`
		RequiredTags []string `json:"requiredTags,omitempty"`
	}

	v1App struct {
		v1ResourceBase
		Details v1AppDetails `json:"details"`
	}
	v1AppDetails struct {
		Source      string              `json:"source,omitempty" doc:"image, git or function"`
		Image       string              `json:"image,omitempty"`
		Repository  string              `json:"repository,omitempty"`
		Branch      string              `json:"branch,omitempty"`
		Runtime     string              `json:"runtime,omitempty"`
		Mode        string              `json:"mode,omitempty"`
		Triggers    []v1FunctionTrigger `json:"triggers,omitempty"`
		Port        int32               `json:"port"`
		Replicas    *int32              `json:"replicas,omitempty"`
		ScaleToZero *v1ScaleToZero      `json:"scaleToZero,omitempty"`
	}
	v1ScaleToZero struct {
		IdleSeconds int32  `json:"idleSeconds"`
		MaxReplicas int32  `json:"maxReplicas"`
		Active      *bool  `json:"active,omitempty" doc:"Whether the service can sleep. Left out until Geass has looked"`
		Message     string `json:"message,omitempty"`
	}
	v1FunctionTrigger struct {
		Name     string `json:"name"`
		Schedule string `json:"schedule" doc:"A cron expression"`
		Path     string `json:"path,omitempty"`
		Payload  string `json:"payload,omitempty"`
	}

	v1Database struct {
		v1ResourceBase
		Details v1DatabaseDetails `json:"details"`
	}
	v1DatabaseDetails struct {
		Engine           string `json:"engine"`
		HighAvailability bool   `json:"highAvailability"`
		Placement        string `json:"placement,omitempty"`
		Version          string `json:"version,omitempty"`
	}

	v1Bucket struct {
		v1ResourceBase
		Details v1BucketDetails `json:"details"`
	}
	v1BucketDetails struct {
		Placement string   `json:"placement,omitempty"`
		Buckets   []string `json:"buckets,omitempty"`
	}

	v1LogicalDatabase struct {
		v1ResourceBase
		Details v1LogicalDatabaseDetails `json:"details"`
	}
	v1LogicalDatabaseDetails struct {
		Server   string `json:"server"`
		Database string `json:"database"`
	}
)

// ---- one resource, with its settings and status ----

type (
	v1Condition struct {
		Type               string    `json:"type"`
		Status             string    `json:"status" doc:"True, False or Unknown"`
		Reason             string    `json:"reason,omitempty"`
		Message            string    `json:"message,omitempty"`
		LastTransitionTime time.Time `json:"lastTransitionTime"`
	}
	v1Enabled struct {
		Enabled bool `json:"enabled"`
	}
	v1RunOn struct {
		Tags []string `json:"tags,omitempty"`
	}
	v1Resources struct {
		Requests v1Amounts `json:"requests,omitzero"`
		Limits   v1Amounts `json:"limits,omitzero"`
	}
	v1Amounts struct {
		CPU    string `json:"cpu,omitempty"`
		Memory string `json:"memory,omitempty"`
	}

	v1ProjectDetail struct {
		Resource v1Project       `json:"resource"`
		Spec     v1ProjectSpec   `json:"spec"`
		Status   v1ProjectStatus `json:"status"`
	}
	v1ProjectSpec struct {
		DisplayName      string             `json:"displayName"`
		Region           string             `json:"region,omitempty"`
		Environments     []string           `json:"environments"`
		RequiredTags     []string           `json:"requiredTags,omitempty"`
		SharedVariables  []v1SharedVariable `json:"sharedVariables,omitempty" doc:"Left out for a caller who cannot read variables"`
		Network          v1ProjectNetwork   `json:"network"`
		EnvironmentQuota *v1Quota           `json:"environmentQuota,omitempty"`
		ProjectQuota     *v1Quota           `json:"projectQuota,omitempty"`
	}
	v1SharedVariable struct {
		Name        string `json:"name"`
		Environment string `json:"environment"`
		Value       string `json:"value,omitempty" doc:"Left out for a secret"`
		Secret      bool   `json:"secret,omitempty"`
	}
	v1ProjectStatus struct {
		QuotaUsage *v1Quota      `json:"quotaUsage,omitempty"`
		Conditions []v1Condition `json:"conditions,omitempty"`
	}
	v1ProjectNetwork struct {
		Isolation          string   `json:"isolation" doc:"Project or None"`
		AllowFromProjects  []string `json:"allowFromProjects"`
		BlockNodeAddresses bool     `json:"blockNodeAddresses"`
	}
	v1Quota struct {
		CPU     string `json:"cpu,omitempty"`
		Memory  string `json:"memory,omitempty"`
		Storage string `json:"storage,omitempty"`
		Pods    *int32 `json:"pods,omitempty"`
	}
	v1ProjectQuota struct {
		Environment *v1Quota `json:"environment,omitempty" doc:"The most each environment can use"`
		Project     *v1Quota `json:"project,omitempty" doc:"The most the whole project can use"`
		Used        *v1Quota `json:"used,omitempty"`
	}
	v1Compliance struct {
		RequiredTags []string             `json:"requiredTags"`
		Region       string               `json:"region"`
		Databases    []complianceDatabase `json:"databases"`
		OpenNodes    []string             `json:"openNodes"`
	}

	v1AppDetail struct {
		Resource v1App       `json:"resource"`
		Spec     v1AppSpec   `json:"spec"`
		Status   v1AppHealth `json:"status"`
	}
	v1AppSpec struct {
		Project            string            `json:"project"`
		Environment        string            `json:"environment"`
		Source             v1AppSource       `json:"source"`
		Port               int32             `json:"port,omitempty"`
		Replicas           *int32            `json:"replicas,omitempty"`
		Ingress            v1Ingress         `json:"ingress"`
		Build              v1AppBuild        `json:"build"`
		Deploy             v1Enabled         `json:"deploy"`
		Resources          v1Resources       `json:"resources"`
		RunOn              v1RunOn           `json:"runOn"`
		Autoscaling        *v1Autoscaling    `json:"autoscaling,omitempty"`
		ScaleToZero        *v1SleepSettings  `json:"scaleToZero,omitempty"`
		Env                []v1EnvVar        `json:"env,omitempty" doc:"Left out for a caller who cannot read variables"`
		ConfigData         map[string]string `json:"configData,omitempty" doc:"Left out for a caller who cannot read variables"`
		SecretKeys         []string          `json:"secretKeys,omitempty" doc:"The names of the secrets, never their values"`
		SharedVariableRefs []string          `json:"sharedVariableRefs,omitempty"`
	}
	v1AppSource struct {
		Image    *v1ImageSource    `json:"image,omitempty"`
		Git      *v1GitSource      `json:"git,omitempty"`
		Function *v1FunctionSource `json:"function,omitempty"`
	}
	v1ImageSource struct {
		Image string `json:"image"`
	}
	v1GitSource struct {
		Repository    string   `json:"repository"`
		Branch        string   `json:"branch"`
		Commit        string   `json:"commit,omitempty"`
		Dockerfile    string   `json:"dockerfile,omitempty"`
		Context       string   `json:"context,omitempty"`
		WaitForCI     bool     `json:"waitForCI,omitempty"`
		WatchPatterns []string `json:"watchPatterns,omitempty"`
	}
	v1FunctionSource struct {
		Runtime  string              `json:"runtime"`
		Code     string              `json:"code"`
		Mode     string              `json:"mode,omitempty"`
		Triggers []v1FunctionTrigger `json:"triggers,omitempty"`
	}
	v1Ingress struct {
		Host       string    `json:"host,omitempty"`
		Path       string    `json:"path,omitempty"`
		TLSEnabled bool      `json:"tlsEnabled,omitempty"`
		Rules      []v1Route `json:"rules,omitempty"`
	}
	v1Route struct {
		Host string `json:"host"`
		Path string `json:"path,omitempty"`
	}
	v1AppBuild struct {
		Command    []string `json:"command,omitempty"`
		Args       []string `json:"args,omitempty"`
		WorkingDir string   `json:"workingDir,omitempty"`
		Cache      bool     `json:"cache,omitempty"`
		Runner     string   `json:"runner,omitempty" doc:"The build runner that is set for the service. Without one, that of its project is used"`
		Repository string   `json:"repository,omitempty" doc:"Where builds of this service push their image, when it is not the default"`
	}
	v1Autoscaling struct {
		MinReplicas          *int32 `json:"minReplicas,omitempty"`
		MaxReplicas          int32  `json:"maxReplicas"`
		TargetCPUUtilization *int32 `json:"targetCPUUtilization,omitempty"`
	}
	v1SleepSettings struct {
		Enabled     bool  `json:"enabled"`
		IdleSeconds int32 `json:"idleSeconds,omitempty"`
		MaxReplicas int32 `json:"maxReplicas,omitempty"`
	}
	v1EnvVar struct {
		Name   string `json:"name"`
		Value  string `json:"value,omitempty" doc:"Left out for a value that comes from a secret or a database"`
		Secret bool   `json:"secret,omitempty"`
	}
	v1AppHealth struct {
		URL                 string        `json:"url,omitempty"`
		Image               string        `json:"image,omitempty" doc:"The image that runs"`
		DNSVerified         bool          `json:"dnsVerified,omitempty"`
		DNSMessage          string        `json:"dnsMessage,omitempty"`
		HealthCheckFailures int32         `json:"healthCheckFailures,omitempty"`
		RolloutPaused       bool          `json:"rolloutPaused,omitempty"`
		Conditions          []v1Condition `json:"conditions,omitempty"`
	}

	v1DatabaseDetail struct {
		Resource v1Database       `json:"resource"`
		Spec     v1DatabaseSpec   `json:"spec"`
		Status   v1DatabaseStatus `json:"status"`
	}
	v1DatabaseSpec struct {
		Project          string             `json:"project,omitempty"`
		Environment      string             `json:"environment,omitempty"`
		Engine           string             `json:"engine,omitempty"`
		Version          string             `json:"version,omitempty"`
		Placement        string             `json:"placement,omitempty" doc:"InCluster or External"`
		Provider         string             `json:"provider,omitempty"`
		Mode             string             `json:"mode,omitempty"`
		HighAvailability bool               `json:"highAvailability,omitempty"`
		Instances        *int32             `json:"instances,omitempty"`
		DatabaseName     string             `json:"databaseName,omitempty"`
		ClusterSize      string             `json:"clusterSize,omitempty"`
		ExternalHost     string             `json:"externalHost,omitempty"`
		ExternalPort     int32              `json:"externalPort,omitempty"`
		StorageSize      string             `json:"storageSize,omitempty"`
		Resources        v1Resources        `json:"resources"`
		Deploy           v1Enabled          `json:"deploy"`
		Backup           *v1BackupSettings  `json:"backup,omitempty"`
		RestoreFrom      *v1RestoreSettings `json:"restoreFrom,omitempty"`
		RunOn            v1RunOn            `json:"runOn"`
	}
	v1BackupSettings struct {
		Enabled       bool  `json:"enabled"`
		RetentionDays int32 `json:"retentionDays,omitempty"`
	}
	v1RestoreSettings struct {
		Archive      string     `json:"archive"`
		RestorePoint string     `json:"restorePoint,omitempty"`
		Time         *time.Time `json:"time,omitempty"`
	}
	v1DatabaseStatus struct {
		Host       string          `json:"host,omitempty"`
		RestoredAt *time.Time      `json:"restoredAt,omitempty"`
		Backup     *v1BackupStatus `json:"backup,omitempty"`
		Conditions []v1Condition   `json:"conditions,omitempty"`
	}
	v1BackupStatus struct {
		State               string     `json:"state" doc:"NeedsStorage, Starting, Protected or AtRisk"`
		Message             string     `json:"message,omitempty"`
		Archive             string     `json:"archive,omitempty"`
		LastBackupTime      *time.Time `json:"lastBackupTime,omitempty"`
		RecoveryWindowStart *time.Time `json:"recoveryWindowStart,omitempty"`
	}

	v1BucketDetail struct {
		Resource v1Bucket       `json:"resource"`
		Spec     v1BucketSpec   `json:"spec"`
		Status   v1BucketStatus `json:"status"`
	}
	v1BucketSpec struct {
		Project      string    `json:"project,omitempty"`
		Environment  string    `json:"environment,omitempty"`
		Engine       string    `json:"engine,omitempty"`
		Placement    string    `json:"placement,omitempty"`
		Region       string    `json:"region,omitempty"`
		Buckets      []string  `json:"buckets,omitempty"`
		CreateBucket bool      `json:"createBucket,omitempty"`
		StorageSize  string    `json:"storageSize,omitempty"`
		Deploy       v1Enabled `json:"deploy"`
	}
	v1BucketStatus struct {
		Endpoint   string        `json:"endpoint,omitempty"`
		Conditions []v1Condition `json:"conditions,omitempty"`
	}

	v1LogicalDatabaseDetail struct {
		Resource v1LogicalDatabase       `json:"resource"`
		Spec     v1LogicalDatabaseSpec   `json:"spec"`
		Status   v1LogicalDatabaseStatus `json:"status"`
	}
	v1LogicalDatabaseSpec struct {
		Project         string `json:"project"`
		Environment     string `json:"environment"`
		ServerRef       string `json:"serverRef"`
		DatabaseName    string `json:"databaseName"`
		ConnectionLimit int32  `json:"connectionLimit,omitempty"`
	}
	v1LogicalDatabaseStatus struct {
		Database   string        `json:"database,omitempty"`
		Username   string        `json:"username,omitempty"`
		Conditions []v1Condition `json:"conditions,omitempty"`
	}
)

// ---- what a change answers ----

type (
	v1ProjectCreated struct {
		Project string `json:"project" doc:"The ID of the new project"`
	}
	v1Created struct {
		OK       bool   `json:"ok"`
		Name     string `json:"name" doc:"The ID of the new resource"`
		Kind     string `json:"kind"`
		Deployed bool   `json:"deployed,omitempty"`
	}
	v1Named struct {
		OK   bool   `json:"ok"`
		Name string `json:"name"`
	}
	v1DeployedCount struct {
		OK       bool `json:"ok"`
		Deployed int  `json:"deployed" doc:"How many resources were deployed"`
	}
	v1AppChange struct {
		OK          bool     `json:"ok"`
		Pending     []string `json:"pending" doc:"The kinds of change that wait for a deploy"`
		Deployed    bool     `json:"deployed"`
		Title       string   `json:"title,omitempty"`
		Detail      string   `json:"detail,omitempty"`
		Applied     string   `json:"applied,omitempty" doc:"none, live or deploy"`
		LiveChanged bool     `json:"liveChanged,omitempty" doc:"Whether some of the change is already in effect"`
	}
	v1SettingsChange struct {
		OK          bool   `json:"ok"`
		Applied     string `json:"applied" doc:"none, live or deploy"`
		LiveChanged bool   `json:"liveChanged"`
	}
	v1ConfigChange struct {
		OK      bool              `json:"ok"`
		Config  map[string]string `json:"config"`
		Pending []string          `json:"pending"`
	}
	v1SecretsChange struct {
		OK      bool     `json:"ok"`
		Secrets []string `json:"secrets"`
		Pending []string `json:"pending"`
	}
	v1Placement struct {
		OK       bool     `json:"ok"`
		Warnings []string `json:"warnings"`
	}
	v1InstallURL struct {
		OK  bool   `json:"ok"`
		URL string `json:"url"`
	}
	v1ServerRetry struct {
		OK     bool   `json:"ok"`
		Name   string `json:"name"`
		Failed bool   `json:"failed"`
	}
	v1ServerRemoved struct {
		OK        bool   `json:"ok"`
		Name      string `json:"name,omitempty"`
		Uninstall string `json:"uninstall,omitempty" doc:"The command to run on a server that joined with a command"`
	}
	v1NodeCordon struct {
		OK       bool   `json:"ok"`
		Name     string `json:"name"`
		Cordoned bool   `json:"cordoned"`
	}
)

// ---- a service's life ----

type (
	v1AppStatusReply struct {
		Name           string         `json:"name"`
		Project        string         `json:"project"`
		Environment    string         `json:"environment"`
		State          string         `json:"state"`
		Message        string         `json:"message"`
		URL            string         `json:"url"`
		Ready          bool           `json:"ready"`
		PendingChanges int            `json:"pendingChanges"`
		Sleeping       bool           `json:"sleeping,omitempty"`
		ScaleToZero    *v1ScaleToZero `json:"scaleToZero,omitempty"`
		Replicas       *v1Replicas    `json:"replicas,omitempty"`
		Build          *v1Build       `json:"build,omitempty"`
		LastAttempt    *v1Attempt     `json:"lastAttempt,omitempty"`
	}
	v1Replicas struct {
		Desired   int32 `json:"desired"`
		Ready     int32 `json:"ready"`
		Available int32 `json:"available"`
	}
	v1Build struct {
		Name           string     `json:"name"`
		Phase          string     `json:"phase"`
		FailureReason  string     `json:"failureReason"`
		SourceRevision string     `json:"sourceRevision"`
		CIState        string     `json:"ciState"`
		Runner         string     `json:"runner,omitempty" doc:"The build runner the build is on. geass is the built-in one"`
		RunURL         string     `json:"runURL,omitempty" doc:"The page of the workflow run, for a build on GitHub Actions"`
		WaitingFor     string     `json:"waitingFor,omitempty" doc:"What the build waits for before it starts"`
		StartedAt      *time.Time `json:"startedAt"`
		CompletedAt    *time.Time `json:"completedAt"`
	}
	v1Attempt struct {
		ID          string           `json:"id"`
		Phase       string           `json:"phase"`
		StartedAt   time.Time        `json:"startedAt"`
		CompletedAt *time.Time       `json:"completedAt"`
		Summary     string           `json:"summary"`
		Errors      []v1AttemptError `json:"errors"`
	}
	v1AttemptError struct {
		RecordedAt time.Time `json:"recordedAt"`
		Message    string    `json:"message"`
	}
	v1Deployment struct {
		ID          string     `json:"id"`
		Phase       string     `json:"phase"`
		Image       string     `json:"image"`
		Commit      string     `json:"commit"`
		Trigger     string     `json:"trigger"`
		Actor       string     `json:"actor"`
		ChangeTitle string     `json:"changeTitle"`
		CreatedAt   time.Time  `json:"createdAt"`
		StartedAt   *time.Time `json:"startedAt"`
		CompletedAt *time.Time `json:"completedAt"`
	}
	v1DeploymentLogs struct {
		ID       string                 `json:"id"`
		Sections []deploymentLogSection `json:"sections"`
	}
	v1Variables struct {
		Secrets            []string          `json:"secrets"`
		SharedVariableRefs []string          `json:"sharedVariableRefs"`
		Env                []v1VariableName  `json:"env"`
		Config             map[string]string `json:"config"`
	}
	v1VariableName struct {
		Name string `json:"name"`
		Kind string `json:"kind" doc:"literal or secret"`
	}
	v1SecretsKey struct {
		PublicKey      string `json:"publicKey"`
		Fingerprint    string `json:"fingerprint"`
		RecoveryIssued bool   `json:"recoveryIssued"`
	}
	v1Logs struct {
		Lines     []logLine `json:"lines"`
		Services  []string  `json:"services"`
		Truncated bool      `json:"truncated"`
		Note      string    `json:"note"`
	}
	v1LogHistory struct {
		Available     bool      `json:"available"`
		Lines         []logLine `json:"lines"`
		Services      []string  `json:"services"`
		Truncated     bool      `json:"truncated,omitempty"`
		RetentionDays int32     `json:"retentionDays,omitempty"`
		Message       string    `json:"message,omitempty"`
		Note          string    `json:"note,omitempty"`
	}
	v1RunLogs struct {
		Lines []logLine `json:"lines"`
		Note  string    `json:"note,omitempty"`
	}
	v1Runtime struct {
		Pods []v1Pod `json:"pods"`
	}
	v1Pod struct {
		Name      string `json:"name"`
		Phase     string `json:"phase"`
		Container string `json:"container"`
	}
	v1Metrics struct {
		Window    string                   `json:"window"`
		Step      int                      `json:"step" doc:"Seconds between two points"`
		Available bool                     `json:"available"`
		Message   string                   `json:"message,omitempty"`
		Series    map[string][]metricPoint `json:"series,omitempty"`
	}
	v1ConnectionDetails struct {
		Keys     []string `json:"keys"`
		Host     string   `json:"host,omitempty"`
		Port     string   `json:"port,omitempty"`
		Database string   `json:"database,omitempty"`
		Username string   `json:"username,omitempty"`
		Password string   `json:"password,omitempty" doc:"Only with ?reveal=true"`
		URI      string   `json:"uri,omitempty" doc:"Only with ?reveal=true"`
		Revealed bool     `json:"revealed,omitempty"`
	}
)

// ---- templates and tokens ----

type (
	v1TemplateSaved struct {
		OK       bool               `json:"ok"`
		Template templates.Template `json:"template"`
		Skipped  []string           `json:"skipped"`
	}
	v1TemplateDeployed struct {
		OK      bool              `json:"ok"`
		Created []createdResource `json:"created" doc:"The drafts that were made. Deploy the environment to start them"`
	}
	v1TokenServices struct {
		Project     string         `json:"project"`
		Environment string         `json:"environment"`
		Services    []tokenService `json:"services"`
	}
)

// v1Free is an answer whose shape is not Geass's to promise: the OpenAPI document.
type v1Free struct{}

// ---- from what is stored ----

func v1Conditions(conditions []metav1.Condition) []v1Condition {
	out := make([]v1Condition, 0, len(conditions))
	for _, c := range conditions {
		out = append(out, v1Condition{Type: c.Type, Status: string(c.Status), Reason: c.Reason, Message: c.Message, LastTransitionTime: c.LastTransitionTime.Time})
	}
	return out
}

func v1ResourcesOf(requirements corev1.ResourceRequirements) v1Resources {
	return v1Resources{Requests: v1AmountsOf(requirements.Requests), Limits: v1AmountsOf(requirements.Limits)}
}

func v1AmountsOf(list corev1.ResourceList) v1Amounts {
	amounts := v1Amounts{}
	if cpu, ok := list[corev1.ResourceCPU]; ok {
		amounts.CPU = cpu.String()
	}
	if memory, ok := list[corev1.ResourceMemory]; ok {
		amounts.Memory = memory.String()
	}
	return amounts
}

func v1Time(t *metav1.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	return &t.Time
}

// v1QuotaOf takes any of the three stored forms of a quota, which have the same fields.
func v1QuotaOf(quota geassv1alpha1.GeassProjectQuota) *v1Quota {
	out := v1Quota{Pods: quota.Pods}
	if quota.CPU != nil {
		out.CPU = quota.CPU.String()
	}
	if quota.Memory != nil {
		out.Memory = quota.Memory.String()
	}
	if quota.Storage != nil {
		out.Storage = quota.Storage.String()
	}
	if out == (v1Quota{}) {
		return nil
	}
	return &out
}

func projectNetworkView(project *geassv1alpha1.GeassProject) v1ProjectNetwork {
	view := v1ProjectNetwork{
		Isolation: string(geassv1alpha1.NetworkIsolationProject), AllowFromProjects: []string{},
		BlockNodeAddresses: geassv1alpha1.ProjectBlocksNodeAddresses(project),
	}
	if network := project.Spec.Network; network != nil {
		if network.Isolation != "" {
			view.Isolation = string(network.Isolation)
		}
		view.AllowFromProjects = append(view.AllowFromProjects, network.AllowFromProjects...)
	}
	return view
}

// The spec views take readVariables, which is whether the caller may read the values of plain variables.

func projectSpecView(project *geassv1alpha1.GeassProject, readVariables bool) (v1ProjectSpec, v1ProjectStatus) {
	spec := v1ProjectSpec{
		DisplayName: project.Spec.DisplayName, Region: project.Spec.Region, Environments: project.Spec.Environments,
		RequiredTags: project.Spec.RequiredTags, Network: projectNetworkView(project),
	}
	if quota := project.Spec.EnvironmentQuota; quota != nil {
		spec.EnvironmentQuota = v1QuotaOf(geassv1alpha1.GeassProjectQuota(*quota))
	}
	if quota := project.Spec.ProjectQuota; quota != nil {
		spec.ProjectQuota = v1QuotaOf(*quota)
	}
	if readVariables {
		for _, variable := range project.Spec.SharedVariables {
			spec.SharedVariables = append(spec.SharedVariables, v1SharedVariable{
				Name: variable.Name, Environment: variable.Environment, Value: variable.Value, Secret: variable.SecretRef != nil,
			})
		}
	}
	status := v1ProjectStatus{Conditions: v1Conditions(project.Status.Conditions)}
	if used := project.Status.QuotaUsage; used != nil {
		status.QuotaUsage = v1QuotaOf(geassv1alpha1.GeassProjectQuota(*used))
	}
	return spec, status
}

func triggerViews(triggers []geassv1alpha1.GeassFunctionTrigger) []v1FunctionTrigger {
	out := make([]v1FunctionTrigger, 0, len(triggers))
	for _, trigger := range triggers {
		out = append(out, v1FunctionTrigger(trigger))
	}
	return out
}

func appSpecView(app *geassv1alpha1.GeassApp, readVariables bool) (v1AppSpec, v1AppHealth) {
	stored := &app.Spec
	spec := v1AppSpec{
		Project: stored.Project, Environment: string(stored.Environment), Port: stored.Port, Replicas: stored.Replicas,
		Ingress: v1Ingress{Host: stored.Ingress.Host, Path: stored.Ingress.Path, TLSEnabled: stored.Ingress.TLSEnabled},
		Build: v1AppBuild{
			Command: stored.Build.Command, Args: stored.Build.Args, WorkingDir: stored.Build.WorkingDir,
			Cache: stored.Build.Cache, Runner: stored.Build.Runner, Repository: stored.Build.Registry.Repository,
		},
		Deploy: v1Enabled{stored.Deploy.Enabled}, Resources: v1ResourcesOf(stored.Resources), RunOn: v1RunOn{stored.RunOn.Tags},
		SharedVariableRefs: stored.SharedVariableRefs,
	}
	for _, rule := range stored.Ingress.Rules {
		spec.Ingress.Rules = append(spec.Ingress.Rules, v1Route(rule))
	}
	if image := stored.Source.Image; image != nil {
		spec.Source.Image = &v1ImageSource{Image: image.Image}
	}
	if git := stored.Source.Git; git != nil {
		spec.Source.Git = &v1GitSource{
			Repository: git.Repository, Branch: git.Branch, Commit: git.Commit, Dockerfile: git.Dockerfile,
			Context: git.Context, WaitForCI: git.WaitForCI, WatchPatterns: git.WatchPatterns,
		}
	}
	if function := stored.Source.Function; function != nil {
		spec.Source.Function = &v1FunctionSource{Runtime: function.Runtime, Code: function.Code, Mode: function.Mode, Triggers: triggerViews(function.Triggers)}
	}
	if scaling := stored.Autoscaling; scaling != nil {
		spec.Autoscaling = &v1Autoscaling{MinReplicas: scaling.MinReplicas, MaxReplicas: scaling.MaxReplicas, TargetCPUUtilization: scaling.TargetCPUUtilization}
	}
	if sleep := stored.ScaleToZero; sleep != nil {
		spec.ScaleToZero = &v1SleepSettings{Enabled: sleep.Enabled, IdleSeconds: sleep.IdleSeconds, MaxReplicas: sleep.MaxReplicas}
	}
	if readVariables {
		for _, variable := range stored.Env {
			spec.Env = append(spec.Env, v1EnvVar{Name: variable.Name, Value: variable.Value, Secret: variable.ValueFrom != nil})
		}
		spec.ConfigData = stored.ConfigData
		for key := range stored.SecretData {
			spec.SecretKeys = append(spec.SecretKeys, key)
		}
		slices.Sort(spec.SecretKeys)
	}
	return spec, v1AppHealth{
		URL: app.Status.URL, Image: app.Status.ResolvedImage, DNSVerified: app.Status.DNSVerified, DNSMessage: app.Status.DNSMessage,
		HealthCheckFailures: app.Status.HealthCheckFailures, RolloutPaused: app.Status.RolloutPaused, Conditions: v1Conditions(app.Status.Conditions),
	}
}

func databaseSpecView(db *geassv1alpha1.GeassDatabase) (v1DatabaseSpec, v1DatabaseStatus) {
	stored := &db.Spec
	spec := v1DatabaseSpec{
		Project: stored.Project, Environment: string(stored.Environment), Engine: string(stored.Engine), Version: stored.Version,
		Placement: string(stored.Placement), Provider: string(stored.Provider), Mode: string(stored.Mode),
		HighAvailability: stored.HighAvailability, Instances: stored.Instances, DatabaseName: stored.DatabaseName,
		ClusterSize: stored.ClusterSize, ExternalHost: stored.ExternalHost, ExternalPort: stored.ExternalPort,
		Resources: v1ResourcesOf(stored.Resources), Deploy: v1Enabled{stored.Deploy.Enabled}, RunOn: v1RunOn{stored.RunOn.Tags},
	}
	if stored.StorageSize != nil {
		spec.StorageSize = stored.StorageSize.String()
	}
	if backup := stored.Backup; backup != nil {
		spec.Backup = &v1BackupSettings{Enabled: backup.Enabled, RetentionDays: backup.RetentionDays}
	}
	if restore := stored.RestoreFrom; restore != nil {
		spec.RestoreFrom = &v1RestoreSettings{Archive: restore.Archive, RestorePoint: restore.RestorePoint, Time: v1Time(restore.Time)}
	}
	status := v1DatabaseStatus{Host: db.Status.Host, RestoredAt: v1Time(db.Status.RestoredAt), Conditions: v1Conditions(db.Status.Conditions)}
	if backup := db.Status.Backup; backup != nil {
		status.Backup = &v1BackupStatus{
			State: string(backup.State), Message: backup.Message, Archive: backup.Archive,
			LastBackupTime: v1Time(backup.LastBackupTime), RecoveryWindowStart: v1Time(backup.RecoveryWindowStart),
		}
	}
	return spec, status
}

func bucketSpecView(store *geassv1alpha1.GeassObjectStore) (v1BucketSpec, v1BucketStatus) {
	stored := &store.Spec
	spec := v1BucketSpec{
		Project: stored.Project, Environment: string(stored.Environment), Engine: string(stored.Engine), Placement: string(stored.Placement),
		Region: stored.Region, Buckets: stored.Buckets, CreateBucket: stored.CreateBucket, Deploy: v1Enabled{stored.Deploy.Enabled},
	}
	if stored.StorageSize != nil {
		spec.StorageSize = stored.StorageSize.String()
	}
	return spec, v1BucketStatus{Endpoint: store.Status.Endpoint, Conditions: v1Conditions(store.Status.Conditions)}
}

func logicalDatabaseSpecView(logical *geassv1alpha1.GeassLogicalDatabase) (v1LogicalDatabaseSpec, v1LogicalDatabaseStatus) {
	return v1LogicalDatabaseSpec{
			Project: logical.Spec.Project, Environment: string(logical.Spec.Environment), ServerRef: logical.Spec.ServerRef,
			DatabaseName: logical.Spec.DatabaseName, ConnectionLimit: logical.Spec.ConnectionLimit,
		}, v1LogicalDatabaseStatus{
			Database: logical.Status.Database, Username: logical.Status.Username, Conditions: v1Conditions(logical.Status.Conditions),
		}
}
