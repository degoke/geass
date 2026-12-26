package dashboard

import "strings"

// auditFieldNames are the form fields that the dashboard and the API have. A record names the ones that were sent, never
// what they held: password says that a password was sent.
var auditFieldNames = func() map[string]bool {
	names := map[string]bool{}
	for name := range strings.FieldsSeq(`
accessKey accessKeyId accountId address addressType allowFromProjects allowedDomains apiToken app appID archive args
autoProvision autoProvisionAllow autoProvisionMax autoscaling backupRetentionDays backups baseEnvironment
blockNodeAddresses branch bucket buildCache bundle clientID clientName clientSecret cloudflareZoneId cluster
clusterSize code command commit compliance configJSON connection connectionLimit connectionRef context cpu cpuLimit
cpuMax cpuRequest createBucket credentials database databaseName deny deploy description deviceCode disabled
displayName dnsVerification dockerfile domain draft dryRun email enabled endpoint engine environment environments
event expiresInDays exposure fallbackRegions fallbackSizes folder from functionCode functionMode functionRuntime
functionTriggers highAvailability host id idleSeconds idpID image insecure inventory inventoryKey isolation issuer
keepExisting keepKey keepPassword keepProjectId keepSecret key kind knownHosts livenessFailureThreshold livenessPath
livenessPeriod livenessPort livenessTimeout maxNodes maxOpen maxProjects maxReplicas maxScaleUp memory memoryLimit
memoryMax memoryRequest metrics minNodeLifetimeMinutes minNodes minReplicas mode name notifyResolved number onlyCreated org
organization orgsClaim orphanPolicy password placement placementRegion placementZone platformClaim platformValues pods
port privateKey profile project projectCpu projectMemory projectPods projectStorage projects provider publicKey purposes query
quotaCPU quotaMemory quotaPods quotaStorage readinessFailureThreshold readinessPath readinessPeriod readinessPort
readinessTimeout recipients refreshMinutes region registryPassword registryUsername remove removeRegistryLogin
replicas repository requireClaim requiredTags reserved reservedTags restorePoint retentionDays revision revokeTokens
role roleClaim roleMap routes runOnTags runtime scaleDownAfterMinutes scaleDownDelayAfterAddMinutes
scaleDownUtilizationPercent scaleToZero scaleToZeroMax scaleUpDelaySeconds scope scopes sealedKey secret
secretAccessKey secretKey security server sessionMinutes setting settings sharedVariable size slug source spareNodes
spot sshKeySecret sshPort sshPrivateKey sshUser staleGraceMinutes storage storageSize subdomain suspend suspended tags
target targetCPU time tls token tunnelCNAMETarget type url userCode username value version waitForCI watchPatterns
webhookSecret workingDir workspace zone zoneId zoneName zonesJson`) {
		names[name] = true
	}
	return names
}()
