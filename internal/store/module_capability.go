package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// 模块能力维度常量。
const (
	ModuleIssues       = "issues"
	ModulePullRequests = "pull_requests"
	ModuleActions      = "actions"
	ModuleSecurity     = "security"
	ModuleForkSync     = "fork_sync"
	ModuleAIReview     = "ai_review"
)

// 模块能力继承来源常量。
const (
	CapabilitySourceGlobal           = "global"
	CapabilitySourceAccount          = "account"
	CapabilitySourceRepository       = "repository"
	CapabilitySourceInstallationGate = "installation_gate"
)

// AllCapabilityModules 定义全部受控能力模块，顺序固定便于 API 输出稳定。
var AllCapabilityModules = []string{
	ModuleIssues,
	ModulePullRequests,
	ModuleActions,
	ModuleSecurity,
	ModuleForkSync,
	ModuleAIReview,
}

// IsValidCapabilityModule 校验模块名称是否合法。
func IsValidCapabilityModule(module string) bool {
	switch strings.TrimSpace(module) {
	case ModuleIssues, ModulePullRequests, ModuleActions, ModuleSecurity, ModuleForkSync, ModuleAIReview:
		return true
	default:
		return false
	}
}

// ModuleForKind 将事件/资源类型映射到对应的能力模块。
func ModuleForKind(kind string) string {
	switch strings.TrimSpace(kind) {
	case WorkItemKindIssue:
		return ModuleIssues
	case WorkItemKindPR:
		return ModulePullRequests
	case WorkflowRunKind:
		return ModuleActions
	case AlertKindDependabot, AlertKindCodeScanning, AlertKindSecretScanning:
		return ModuleSecurity
	default:
		return ""
	}
}

// ModuleCapabilityPolicy 持久化按稳定 GitHub Account ID（及可选仓库覆盖）键控的模块能力策略。
type ModuleCapabilityPolicy struct {
	ID                string    `json:"id"`
	AccountID         int64     `json:"account_id"`
	RepositoryID      string    `json:"repository_id,omitempty"`
	Module            string    `json:"module"`
	Enabled           bool      `json:"enabled"`
	AutoEnabled       bool      `json:"auto_enabled"`
	ManualReadEnabled bool      `json:"manual_read_enabled"`
	WriteEnabled      bool      `json:"write_enabled"`
	UpdatedBy         string    `json:"updated_by,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// ResolvedModuleScope 表示解析后的五层模块能力语义与继承来源。
// 明确区分：
// 1) Allowed: 功能是否允许使用
// 2) AutoEnabled: 自动任务/后台调度是否开启
// 3) ManualReadAllowed: 手动只读操作是否允许
// 4) WriteAllowed: GitHub 写操作是否允许
// 5) Authorized: GitHub 实际授权是否有效
type ResolvedModuleScope struct {
	Module            string `json:"module"`
	AccountID         int64  `json:"account_id"`
	InstallationID    int64  `json:"installation_id,omitempty"`
	RepositoryID      string `json:"repository_id,omitempty"`
	Allowed           bool   `json:"allowed"`
	AutoEnabled       bool   `json:"auto_enabled"`
	ManualReadAllowed bool   `json:"manual_read_allowed"`
	WriteAllowed      bool   `json:"write_allowed"`
	Authorized        bool   `json:"authorized"`
	Explicit          bool   `json:"explicit"`
	Source            string `json:"source"`
	GateReason        string `json:"gate_reason,omitempty"`
	MonitorEnabled    bool   `json:"monitor_enabled"`
	ForkSyncEnabled   bool   `json:"fork_sync_enabled"`
}

// ModuleCapabilityStore 管理模块能力策略持久化。
type ModuleCapabilityStore interface {
	Get(ctx context.Context, accountID int64, repositoryID string, module string) (ModuleCapabilityPolicy, error)
	ListByAccount(ctx context.Context, accountID int64, repositoryID string) ([]ModuleCapabilityPolicy, error)
	Upsert(ctx context.Context, policy ModuleCapabilityPolicy) (ModuleCapabilityPolicy, error)
	Delete(ctx context.Context, accountID int64, repositoryID string, module string) error
}

// ResolveAccountModuleScope 在给定 Installation 上解析某模块的五层能力语义。
// 下级配置绝不能绕过上层 MonitorEnabled/ForkSyncEnabled、撤权或暂停门控。
func ResolveAccountModuleScope(ctx context.Context, data Store, installation GitHubInstallation, module string) (ResolvedModuleScope, error) {
	module = strings.TrimSpace(module)
	res := ResolvedModuleScope{
		Module:          module,
		AccountID:       installation.AccountID,
		InstallationID:  installation.InstallationID,
		MonitorEnabled:  installation.MonitorEnabled,
		ForkSyncEnabled: installation.ForkSyncEnabled,
		Source:          CapabilitySourceGlobal,
	}
	if !IsValidCapabilityModule(module) {
		res.Source = CapabilitySourceInstallationGate
		res.GateReason = "unknown_module"
		return res, nil
	}
	// 1. 校验 GitHub Installation 实际授权与上层安全门控。
	if installation.Revoked {
		res.Source = CapabilitySourceInstallationGate
		res.GateReason = "installation_revoked"
		return res, nil
	}
	if installation.Suspended == "true" {
		res.Source = CapabilitySourceInstallationGate
		res.GateReason = "installation_suspended"
		return res, nil
	}
	if module == ModuleForkSync {
		if !installation.AllowsForkSync() {
			res.Source = CapabilitySourceInstallationGate
			res.GateReason = "fork_sync_disabled"
			return res, nil
		}
	} else {
		if !installation.AllowsMonitor() {
			res.Source = CapabilitySourceInstallationGate
			res.GateReason = "monitor_disabled"
			return res, nil
		}
	}

	// 上层安装授权有效。
	res.Authorized = true
	// 全局默认：向后兼容现有行为，不破坏未显式配置时的读写与自动调度。
	res.Allowed = true
	res.AutoEnabled = true
	res.ManualReadAllowed = true
	res.WriteAllowed = true

	// 2. 叠加账户级显式策略（按稳定 AccountID 键控）。
	if data != nil && installation.AccountID > 0 {
		policy, err := data.ModuleCapabilities().Get(ctx, installation.AccountID, "", module)
		if err == nil {
			res.Explicit = true
			res.Source = CapabilitySourceAccount
			res.Allowed = policy.Enabled
			res.AutoEnabled = policy.Enabled && policy.AutoEnabled
			res.ManualReadAllowed = policy.Enabled && policy.ManualReadEnabled
			res.WriteAllowed = policy.Enabled && policy.WriteEnabled
			if !policy.Enabled {
				res.GateReason = "account_module_disabled"
			}
		} else if !errors.Is(err, ErrNotFound) {
			return ResolvedModuleScope{}, err
		}
	}
	return res, nil
}

// ResolveAccountModuleMatrix 返回指定 Installation 下全部能力模块的解析结果矩阵。
func ResolveAccountModuleMatrix(ctx context.Context, data Store, installation GitHubInstallation) ([]ResolvedModuleScope, error) {
	out := make([]ResolvedModuleScope, 0, len(AllCapabilityModules))
	for _, module := range AllCapabilityModules {
		resolved, err := ResolveAccountModuleScope(ctx, data, installation, module)
		if err != nil {
			return nil, err
		}
		out = append(out, resolved)
	}
	return out, nil
}

// ResolveRepositoryModuleScope 在仓库维度解析「全局 → 账户 → 仓库」三层继承后的模块能力。
func ResolveRepositoryModuleScope(ctx context.Context, data Store, repo Repository, module string) (ResolvedModuleScope, error) {
	module = strings.TrimSpace(module)
	// 独立公开仓库不依赖 GitHub App Installation。
	if repo.Type != RepositoryTypeInstallation || repo.InstallationID == nil || strings.TrimSpace(*repo.InstallationID) == "" {
		allowed := repoAllowsModuleLocal(repo, module)
		res := ResolvedModuleScope{
			Module:            module,
			RepositoryID:      repo.ID,
			Allowed:           allowed,
			AutoEnabled:       allowed,
			ManualReadAllowed: allowed,
			WriteAllowed:      false,
			Authorized:        true,
			Source:            CapabilitySourceRepository,
		}
		if !allowed {
			res.GateReason = "repository_module_disabled"
		}
		return res, nil
	}
	if data == nil {
		return ResolvedModuleScope{
			Module:       module,
			RepositoryID: repo.ID,
			Source:       CapabilitySourceInstallationGate,
			GateReason:   "store_unavailable",
		}, nil
	}
	installation, err := lookupInstallationBinding(ctx, data.Installations(), *repo.InstallationID)
	if errors.Is(err, ErrNotFound) {
		return ResolvedModuleScope{
			Module:       module,
			RepositoryID: repo.ID,
			Source:       CapabilitySourceInstallationGate,
			GateReason:   "installation_not_found",
		}, nil
	}
	if err != nil {
		return ResolvedModuleScope{}, err
	}

	res, err := ResolveAccountModuleScope(ctx, data, installation, module)
	if err != nil {
		return ResolvedModuleScope{}, err
	}
	res.RepositoryID = repo.ID
	if !res.Allowed {
		return res, nil
	}

	// 普通值守模块受仓库归档与仓库级开关约束；Fork Sync 有独立的 ForkSyncState 生命周期。
	if module != ModuleForkSync {
		if repo.IsArchived || repo.SyncStatus == SyncStatusArchived || repo.SyncStatus == SyncStatusUnavailable {
			res.Allowed = false
			res.AutoEnabled = false
			res.ManualReadAllowed = false
			res.WriteAllowed = false
			res.Source = CapabilitySourceRepository
			res.GateReason = "repository_archived"
			return res, nil
		}
		if !repo.MonitorEnabled {
			res.Allowed = false
			res.AutoEnabled = false
			res.ManualReadAllowed = false
			res.WriteAllowed = false
			res.Source = CapabilitySourceRepository
			res.GateReason = "repository_monitor_disabled"
			return res, nil
		}
		if !repoAllowsModuleLocal(repo, module) {
			res.Allowed = false
			res.AutoEnabled = false
			res.ManualReadAllowed = false
			res.WriteAllowed = false
			res.Source = CapabilitySourceRepository
			res.GateReason = "repository_module_disabled"
			return res, nil
		}
	}

	return applyRepositoryModulePolicy(ctx, data, repo.ID, res)
}

// ResolveForkSyncModuleScope 使用实际发现并授权仓库的安装解析能力。
// 仓库纳管记录可绑定另一安装，仓库级策略仍从执行账户下读取。
func ResolveForkSyncModuleScope(ctx context.Context, data Store, installation GitHubInstallation, githubRepoID int64) (ResolvedModuleScope, error) {
	res, err := ResolveAccountModuleScope(ctx, data, installation, ModuleForkSync)
	if err != nil || !res.Allowed || githubRepoID <= 0 {
		return res, err
	}
	repo, err := data.Repositories().GetByGitHubRepoID(ctx, githubRepoID)
	if errors.Is(err, ErrNotFound) {
		return res, nil
	}
	if err != nil {
		return ResolvedModuleScope{}, err
	}
	if repo.Type != RepositoryTypeInstallation {
		return res, nil
	}
	res.RepositoryID = repo.ID
	return applyRepositoryModulePolicy(ctx, data, repo.ID, res)
}

func applyRepositoryModulePolicy(ctx context.Context, data Store, repoID string, res ResolvedModuleScope) (ResolvedModuleScope, error) {
	// 仓库级显式策略覆盖（模型留位：若存在则叠加，仍不可绕过上层停用）。
	if res.AccountID > 0 && repoID != "" {
		policy, err := data.ModuleCapabilities().Get(ctx, res.AccountID, repoID, res.Module)
		if err == nil {
			res.Explicit = true
			res.Source = CapabilitySourceRepository
			res.Allowed = res.Allowed && policy.Enabled
			res.AutoEnabled = res.Allowed && res.AutoEnabled && policy.AutoEnabled
			res.ManualReadAllowed = res.Allowed && res.ManualReadAllowed && policy.ManualReadEnabled
			res.WriteAllowed = res.Allowed && res.WriteAllowed && policy.WriteEnabled
			if !res.Allowed {
				res.GateReason = "repository_module_disabled"
			}
		} else if !errors.Is(err, ErrNotFound) {
			return ResolvedModuleScope{}, err
		}
	}
	return res, nil
}

// RepositoryAllowsModule 快捷判定仓库是否允许使用指定模块。
func RepositoryAllowsModule(ctx context.Context, data Store, repo Repository, module string) bool {
	res, err := ResolveRepositoryModuleScope(ctx, data, repo, module)
	return err == nil && res.Allowed && res.Authorized
}

// RepositoryAllowsModuleAuto 快捷判定仓库是否允许自动任务/轮询/Webhook 自动触发指定模块。
func RepositoryAllowsModuleAuto(ctx context.Context, data Store, repo Repository, module string) bool {
	res, err := ResolveRepositoryModuleScope(ctx, data, repo, module)
	return err == nil && res.Allowed && res.AutoEnabled && res.Authorized
}

// RepositoryAllowsModuleManualRead 判定仓库是否允许手动触发指定模块的只读操作。
func RepositoryAllowsModuleManualRead(ctx context.Context, data Store, repo Repository, module string) bool {
	res, err := ResolveRepositoryModuleScope(ctx, data, repo, module)
	return err == nil && res.Allowed && res.ManualReadAllowed && res.Authorized
}

// RepositoryAllowsModuleWrite 快捷判定仓库是否允许对 GitHub 执行指定模块的写操作。
func RepositoryAllowsModuleWrite(ctx context.Context, data Store, repo Repository, module string) bool {
	res, err := ResolveRepositoryModuleScope(ctx, data, repo, module)
	return err == nil && res.Allowed && res.WriteAllowed && res.Authorized
}

func repoAllowsModuleLocal(repo Repository, module string) bool {
	if !repo.MonitorEnabled || repo.IsArchived || repo.SyncStatus == SyncStatusArchived || repo.SyncStatus == SyncStatusUnavailable {
		return false
	}
	switch module {
	case ModuleIssues:
		return repo.IssuesEnabled
	case ModulePullRequests:
		return repo.PrEnabled
	case ModuleActions:
		return repo.ActionsEnabled
	case ModuleSecurity:
		return repo.AlertsEnabled
	case ModuleAIReview:
		return repo.PrEnabled
	case ModuleForkSync:
		return true
	default:
		return false
	}
}

func lookupInstallationBinding(ctx context.Context, installations InstallationStore, binding string) (GitHubInstallation, error) {
	raw := strings.TrimSpace(binding)
	if id, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
		return installations.GetByInstallationID(ctx, id)
	}
	return installations.Get(ctx, raw)
}
