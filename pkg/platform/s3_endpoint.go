package platform

import (
	"net/url"
	"regexp"
	"strings"
)

const defaultS3Region = "us-east-1"

// NormalizeS3Endpoint checks the address of an S3-compatible storage that a person typed, and returns it as
// https://host[:port]. The bucket is asked for separately, so a path is refused.
func NormalizeS3Endpoint(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", UserError("Enter the address of the storage, such as https://s3.example.com")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	switch {
	case err != nil || parsed.Hostname() == "":
		return "", UserError("Enter the address of the storage, such as https://s3.example.com")
	case !strings.EqualFold(parsed.Scheme, "https"):
		return "", UserError("The address of the storage must start with https://")
	case parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "":
		return "", UserError("Enter only the address of the storage, without a key or other parameters")
	case parsed.Path != "":
		return "", UserError("Enter the address of the storage without the bucket name")
	}
	host := strings.ToLower(parsed.Host)
	if !s3EndpointHost.MatchString(host) {
		return "", UserError("Enter the address of the storage, such as https://s3.example.com")
	}
	if name := strings.ToLower(parsed.Hostname()); strings.HasSuffix(name, ".amazonaws.com") {
		return "", UserError("For AWS, add an AWS connection")
	}
	return "https://" + host, nil
}

var (
	s3EndpointHost = regexp.MustCompile(`^[a-z0-9.:\[\]-]+$`)

	// s3RegionHosts are the storages that say their region in their address.
	s3RegionHosts = []*regexp.Regexp{
		regexp.MustCompile(`^s3\.([a-z0-9-]+)\.backblazeb2\.com$`),
		regexp.MustCompile(`^s3\.([a-z0-9-]+)\.wasabisys\.com$`),
		regexp.MustCompile(`^([a-z0-9-]+)\.digitaloceanspaces\.com$`),
		regexp.MustCompile(`^([a-z0-9-]+)\.your-objectstorage\.com$`),
		regexp.MustCompile(`^s3\.([a-z0-9-]+)\.scw\.cloud$`),
		regexp.MustCompile(`^s3\.([a-z0-9-]+)\.io\.cloud\.ovh\.(?:net|us)$`),
	}
)

// S3EndpointRegion is the region to sign requests with when none was given: the one in the address, "auto" for
// Cloudflare R2, and the default that most storages accept.
func S3EndpointRegion(endpoint string) string {
	host := strings.TrimPrefix(endpoint, "https://")
	if name, _, found := strings.Cut(host, ":"); found {
		host = name
	}
	if strings.HasSuffix(host, ".r2.cloudflarestorage.com") {
		return "auto"
	}
	for _, pattern := range s3RegionHosts {
		if match := pattern.FindStringSubmatch(host); match != nil {
			return match[1]
		}
	}
	return defaultS3Region
}
