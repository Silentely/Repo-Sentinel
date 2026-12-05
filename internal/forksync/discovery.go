// Package forksync implements GitHub fork inventory and upstream synchronization.
package forksync

import (
	"context"
	"errors"
	"fmt"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
)

// DiscoveryItem retains an inventory entry even if its detail request fails.
// A detail error must never be treated as a removal from the installation.
type DiscoveryItem struct {
	Inventory  githubx.InstallationRepo
	Repository githubx.ForkDetails
	Err        error
}

// Discover returns a snapshot indexed by GitHub repository ID for one installation.
// Only a successful inventory walk can be used to identify removed repositories.
func Discover(ctx context.Context, client *githubx.AppClient, installationID int64) (map[int64]DiscoveryItem, error) {
	token, err := client.InstallationToken(ctx, installationID)
	if err != nil {
		return nil, err
	}
	return discoverInstallation(ctx, client, token)
}

func discoverInstallation(ctx context.Context, client *githubx.AppClient, token string) (map[int64]DiscoveryItem, error) {
	forks, err := discoverInventory(ctx, client, token)
	if err != nil {
		return nil, err
	}
	for id, item := range forks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		details, err := detail(ctx, client, token, item.Inventory)
		if err == nil {
			item.Repository = details
		}
		item.Err = err
		forks[id] = item
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return forks, nil
}

func discoverInventory(ctx context.Context, client *githubx.AppClient, token string) (map[int64]DiscoveryItem, error) {
	forks := make(map[int64]DiscoveryItem)
	for page := 1; ; page++ {
		repositories, _, err := client.ListInstallationRepositories(ctx, token, page)
		if err != nil {
			return nil, fmt.Errorf("installation repository inventory: %w", err)
		}
		for _, repo := range repositories {
			if repo.Fork && repo.ID > 0 {
				forks[repo.ID] = DiscoveryItem{Inventory: repo}
			}
		}
		if len(repositories) < 100 {
			break
		}
	}
	return forks, nil
}

func detail(ctx context.Context, client *githubx.AppClient, token string, repo githubx.InstallationRepo) (githubx.ForkDetails, error) {
	details, err := client.GetForkDetails(ctx, token, repo.FullName)
	if err == nil && (details.ID != repo.ID || !details.Fork) {
		return githubx.ForkDetails{}, errors.New("repository identity differs from installation inventory")
	}
	return details, err
}
