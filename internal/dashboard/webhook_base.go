package dashboard

import (
	"os"
	"strings"
)

// envWebhookURL is the organization's own address on hosted Geass, which its GitHub App sends webhooks to.
const envWebhookURL = "GEASS_WEBHOOK_URL"

// webhookBase is where GitHub sends this dashboard's webhooks.
func webhookBase(dashboardURL string) string {
	if v := strings.TrimSpace(os.Getenv(envWebhookURL)); v != "" {
		return strings.TrimRight(v, "/")
	}
	return strings.TrimRight(dashboardURL, "/")
}
