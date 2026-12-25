package platform

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeS3Endpoint(t *testing.T) {
	for raw, want := range map[string]string{
		"https://s3.eu-central-003.backblazeb2.com":   "https://s3.eu-central-003.backblazeb2.com",
		" https://ACC.r2.cloudflarestorage.com/ ":     "https://acc.r2.cloudflarestorage.com",
		"fsn1.your-objectstorage.com":                 "https://fsn1.your-objectstorage.com",
		"https://storage.example.com:9000":            "https://storage.example.com:9000",
		"https://notamazonaws.com.example.com":        "https://notamazonaws.com.example.com",
		"https://203.0.113.9":                         "https://203.0.113.9",
		"HTTPS://nyc3.digitaloceanspaces.com":         "https://nyc3.digitaloceanspaces.com",
		"https://s3.eu-central-1.wasabisys.com//////": "https://s3.eu-central-1.wasabisys.com",
	} {
		got, err := NormalizeS3Endpoint(raw)
		require.NoError(t, err, raw)
		require.Equal(t, want, got)
	}
	for raw, want := range map[string]string{
		"":                                   "Enter the address",
		"http://s3.example.com":              "must start with https://",
		"https://s3.example.com/backups":     "without the bucket name",
		"https://key:pass@s3.example.com":    "without a key",
		"https://s3.example.com?a=b":         "without a key",
		"https://s3.eu-west-1.amazonaws.com": "add an AWS connection",
		"https://bad_host.example.com":       "Enter the address",
	} {
		_, err := NormalizeS3Endpoint(raw)
		require.ErrorContains(t, err, want, raw)
		require.True(t, IsUserError(err), raw)
	}
}

func TestS3EndpointRegionComesFromTheAddress(t *testing.T) {
	for endpoint, want := range map[string]string{
		"":                                     "us-east-1",
		"https://acc.r2.cloudflarestorage.com": "auto",
		"https://acc.eu.r2.cloudflarestorage.com":   "auto",
		"https://s3.eu-central-003.backblazeb2.com": "eu-central-003",
		"https://s3.eu-central-1.wasabisys.com":     "eu-central-1",
		"https://nyc3.digitaloceanspaces.com":       "nyc3",
		"https://fsn1.your-objectstorage.com":       "fsn1",
		"https://s3.example.com:9000":               "us-east-1",
	} {
		require.Equal(t, want, S3EndpointRegion(endpoint), endpoint)
	}
}
