package syncx

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

// 仓库清单同步的配置级错误，由 HTTP 层映射为具体状态码。
var (
	// ErrAppNotConfigured GitHub App 未配置或不可用。
	// 统一复用 githubx 的 sentinel，保证 errors.Is 判定跨包一致
	//（githubx.AppJWT 与 syncx.ReconcileRepository 返回同一错误）。
	ErrAppNotConfigured = githubx.ErrAppNotConfigured
	// ErrNoInstallation 本地尚无任何 GitHub App 安装。
	ErrNoInstallation = errors.New("github_no_installation")
)

// SyncInstallationResult 一次安装仓库清单同步的结果。
type SyncInstallationResult struct {
	Installations int    `json:"installations"`
	Imported      int    `json:"imported_or_updated"`
	LastError     string `json:"last_error,omitempty"`
}

// SyncInstallations 用 Installation Token 拉取 GitHub 上已授权仓库并写入本地（基线状态）。
// 用于补救「installation 事件已到但旧版本未解析 repositories」或主动刷新授权范围。
// 返回结果与配置级错误（App 未配置 / 无安装）；单安装级失败不中断，记入 result.LastError。
func (r *Reconciler) SyncInstallations(ctx context.Context, maxPages int) (SyncInstallationResult, error) {
	if r.GitHub == nil || !r.GitHub.Configured() {
		return SyncInstallationResult{}, ErrAppNotConfigured
	}
	started := time.Now().UTC()
	installations, err := r.Store.Installations().List(ctx)
	if err != nil {
		return SyncInstallationResult{}, err
	}
	if len(installations) == 0 {
		return SyncInstallationResult{}, ErrNoInstallation
	}
	if maxPages <= 0 {
		maxPages = 20
	}
	result := SyncInstallationResult{Installations: len(installations)}
	// 一次性加载本地仓库建 full_name→repo 映射，避免对每个安装仓库 GetByFullName 的
	// N+1 查询（安装仓库多时一轮同步数百次单查）。映射不完整时中止，避免用新仓库
	// baseline 语义覆盖已有仓库的 active、archived 或 unavailable 状态。
	existingByFullName, err := loadExistingRepositories(ctx, r.Store.Repositories())
	if err != nil {
		r.warn("load local repositories failed", 0, "installation_repo_map_load_failed", err)
		return result, err
	}
installationsLoop:
	for _, inst := range installations {
		if !inst.AllowsMonitor() {
			continue
		}
		token, err := r.GitHub.InstallationToken(ctx, inst.InstallationID)
		if err != nil {
			result.LastError = err.Error()
			r.warn("installation token failed", inst.InstallationID, "installation_token_failed", err)
			continue
		}
		instID := inst.ID
		if _, err := r.GitHub.ReadInstallationToken(ctx, inst.InstallationID); err != nil {
			r.warn("read-only installation token failed", inst.InstallationID, "installation_read_token_failed", err)
		}
		for page := 1; page <= maxPages; page++ {
			repos, _, err := r.GitHub.ListInstallationRepositories(ctx, token, page)
			if err != nil {
				result.LastError = err.Error()
				r.warn("list installation repositories failed", inst.InstallationID, "installation_repo_list_failed", err)
				break
			}
			if len(repos) == 0 {
				break
			}
			for _, gr := range repos {
				fullName := strings.TrimSpace(gr.FullName)
				if fullName == "" {
					continue
				}
				owner, name := gr.Owner.Login, gr.Name
				parts := strings.SplitN(fullName, "/", 2)
				if len(parts) == 2 {
					if owner == "" {
						owner = parts[0]
					}
					if name == "" {
						name = parts[1]
					}
				}
				htmlURL := strings.TrimSpace(gr.HTMLURL)
				if htmlURL == "" {
					htmlURL = "https://github.com/" + fullName
				}
				repoID := gr.ID
				in := store.Repository{
					Type:           store.RepositoryTypeInstallation,
					SyncStatus:     store.SyncStatusBaseline,
					GitHubRepoID:   &repoID,
					Owner:          owner,
					Name:           name,
					FullName:       fullName,
					InstallationID: &instID,
					IsArchived:     gr.Archived,
					IsPrivate:      gr.Private,
					HTMLURL:        htmlURL,
					DefaultBranch:  gr.DefaultBranch,
				}
				err := r.Store.WithTx(ctx, func(tx store.Store) error {
					allowed, err := tx.Installations().LockMonitorScope(ctx, instID, started)
					if err != nil {
						return err
					}
					if !allowed {
						return store.ErrConflict
					}
					existing, ok := existingByFullName[fullName]
					if repoID > 0 && (!ok || existing.GitHubRepoID == nil || *existing.GitHubRepoID != repoID) {
						existing, err = tx.Repositories().GetByGitHubRepoID(ctx, repoID)
						if err != nil && !errors.Is(err, store.ErrNotFound) {
							return err
						}
						ok = err == nil
					}
					if ok {
						in.ID = existing.ID
						if existing.SyncStatus != "" {
							in.SyncStatus = existing.SyncStatus
						}
						if gr.Archived && existing.SyncStatus != store.SyncStatusArchived &&
							collapseArchived(ctx, tx, r.Logger, "installation sync archived repo state update failed", existing) {
							in.SyncStatus = store.SyncStatusArchived
						}
						if existing.IsArchived {
							in.IsArchived = true
						}
					} else {
						now := time.Now().UTC()
						in.BaselineStartedAt = &now
					}
					_, err = tx.Repositories().Upsert(ctx, in)
					return err
				})
				if errors.Is(err, store.ErrConflict) {
					// The scope changed while GitHub was serving this page.
					continue installationsLoop
				}
				if err != nil {
					result.LastError = err.Error()
					continue
				}
				result.Imported++
			}
			if len(repos) < 100 {
				break
			}
		}
	}
	return result, nil
}

// loadExistingRepositories 构建 full_name→repo 映射；任一页读取失败都返回错误，
// 禁止调用方用不完整映射把已有仓库当成新仓库写回 baseline。
func loadExistingRepositories(ctx context.Context, repositories store.RepositoryStore) (map[string]store.Repository, error) {
	var existingByFullName map[string]store.Repository
	for page := 1; ; page++ {
		repos, res, err := repositories.List(ctx, store.ListFilter{Page: page, PerPage: 100})
		if err != nil {
			return nil, err
		}
		if existingByFullName == nil {
			existingByFullName = make(map[string]store.Repository, res.Total)
		}
		for _, repo := range repos {
			existingByFullName[repo.FullName] = repo
		}
		if page*res.PerPage >= res.Total || len(repos) == 0 {
			break
		}
	}
	if existingByFullName == nil {
		existingByFullName = make(map[string]store.Repository)
	}
	return existingByFullName, nil
}

// warn 统一安装同步路径的 Warn 留痕：必带 error_code 便于按码归类检索；
// installationID 为 0 表示与具体安装无关（如映射加载失败），不挂该字段。
func (r *Reconciler) warn(msg string, installationID int64, code string, err error) {
	if r.Logger == nil {
		return
	}
	args := []any{"error_code", code, "error", err.Error()}
	if installationID > 0 {
		args = append([]any{"installation_id", installationID}, args...)
	}
	r.Logger.Warn(msg, args...)
}
