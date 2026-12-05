package githubx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// ForkWriteToken issues a token granting one write capability on one repository.
// Scoped tokens never enter the shared installation cache.
func (c *AppClient) ForkWriteToken(ctx context.Context, installationID, repositoryID int64, permission string) (string, error) {
	if installationID <= 0 || repositoryID <= 0 || (permission != "contents" && permission != "pull_requests" && permission != "workflows") {
		return "", errors.New("invalid Fork Sync token scope")
	}
	jwt, err := c.AppJWT()
	if err != nil {
		return "", err
	}
	permissions := map[string]string{permission: "write"}
	if permission == "workflows" {
		permissions["contents"] = "write"
	}
	input := struct {
		RepositoryIDs []int64           `json:"repository_ids"`
		Permissions   map[string]string `json:"permissions"`
	}{[]int64{repositoryID}, permissions}
	var result struct {
		Token       string            `json:"token"`
		ExpiresAt   time.Time         `json:"expires_at"`
		Permissions map[string]string `json:"permissions"`
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", installationID)
	_, _, _, err = c.doJSONWithBody(ctx, http.MethodPost, path, jwt, "", input, &result)
	if err != nil {
		return "", err
	}
	for key := range permissions {
		if result.Permissions[key] != "write" {
			return "", nil
		}
	}
	if result.Token == "" || time.Until(result.ExpiresAt) < 30*time.Second {
		return "", errors.New("unusable scoped GitHub token")
	}
	return result.Token, nil
}
