package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/baldaworks/runtime/v2/agentconfig"
)

// DiscoverModels reads the catalog only on an administrator's explicit request.
// Never return upstream errors, command diagnostics or credentials to the browser.
func DiscoverModels(ctx context.Context, driver, key string) []string {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var ids []string
	if driver == agentconfig.AgentTypeOpenCodeACP {
		ids = openCodeModels(ctx)
	} else if key = strings.TrimSpace(key); key != "" {
		ids = hostedModels(ctx, driver, key)
	}
	ids = slices.DeleteFunc(ids, func(id string) bool {
		return id == "" || len(id) > 512 || strings.ContainsAny(id, " \r\n\t") || (key != "" && strings.Contains(id, key))
	})
	slices.Sort(ids)
	return slices.Compact(ids)
}

func openCodeModels(ctx context.Context) []string {
	cmd := exec.CommandContext(ctx, "opencode", "models")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var ids []string
	for line := range strings.SplitSeq(string(out), "\n") {
		id := strings.TrimSpace(line)
		if prefix, name, ok := strings.Cut(id, "/"); ok && prefix != "" && name != "" && !strings.ContainsRune(id, '\x1b') {
			ids = append(ids, id)
		}
	}
	return ids
}

func hostedModels(ctx context.Context, driver, key string) []string {
	const googleModels = "https://generativelanguage.googleapis.com/v1beta/models?pageSize=1000"
	var endpoint string
	switch driver {
	case agentconfig.AgentTypeOpenAI:
		base := os.Getenv("OPENAI_BASE_URL")
		if base == "" {
			base = "https://api.openai.com/v1"
		}
		endpoint = strings.TrimRight(base, "/") + "/models"
	case agentconfig.AgentTypeDeepSeek:
		endpoint = "https://api.deepseek.com/models"
	case agentconfig.AgentTypeAIStudio:
		endpoint = googleModels
	default:
		return nil
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var ids []string
	for range 10 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil
		}
		if driver == agentconfig.AgentTypeAIStudio {
			req.Header.Set("x-goog-api-key", key)
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		res, err := client.Do(req)
		if err != nil {
			return nil
		}
		var body struct {
			Data   []struct{ ID string }
			Models []struct {
				Name                       string
				SupportedGenerationMethods []string
			}
			NextPageToken string
		}
		err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&body)
		_ = res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK {
			return nil
		}
		if driver != agentconfig.AgentTypeAIStudio {
			for _, model := range body.Data {
				ids = append(ids, model.ID)
			}
			return ids
		}
		for _, model := range body.Models {
			if slices.Contains(model.SupportedGenerationMethods, "generateContent") {
				ids = append(ids, strings.TrimPrefix(model.Name, "models/"))
			}
		}
		if body.NextPageToken == "" {
			return ids
		}
		endpoint = googleModels + "&pageToken=" + url.QueryEscape(body.NextPageToken)
	}
	return nil
}
