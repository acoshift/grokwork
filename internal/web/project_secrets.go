package web

import "github.com/acoshift/grokwork/internal/config"

// secretsJSON lists the secrets of a project. The values stay on the server.
func secretsJSON(list []config.SecretItem) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, x := range list {
		out = append(out, map[string]any{"name": x.Name, "changedAt": userMCPTimeJSON(x.ChangedAt), "changedBy": x.ChangedBy})
	}
	return out
}
