package store

import (
	"context"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repository"
	"github.com/oklog/ulid/v2"
)

func newID() string { return ulid.Make().String() }

// retentionBatchSize 单批物理删除条数上限，避免超大事务长期独占写锁造成 busy_timeout。
const retentionBatchSize = 1000

// repoFullNameByID 批量查询仓库全名，返回 id→full_name 映射。
// 已改为从仓库 ID 集合缓存解析（见 repositoryNames）：列表页每页一次额外查询被
// 一次全表扫描（id/is_archived/full_name）取代，且该扫描本来就已发生。
func repositoryNames(ctx context.Context, client *entclient.Client, ids []string, cache *ttlValueCache[cachedRepoIDs]) map[string]string {
	if len(ids) == 0 {
		return nil
	}
	// 缓存内已带全名（TTL 与列表查询同源，写入路径即时失效）：直接过滤构建，
	// 不产生额外查询；缓存未命中时回退按需直查。
	sets, setsErr := repoIDSets(ctx, client, cache)
	if setsErr == nil && sets.names != nil {
		out := make(map[string]string, len(ids))
		for _, id := range ids {
			if n, ok := sets.names[id]; ok {
				out[id] = n
			}
		}
		return out
	}
	seen := make(map[string]struct{}, len(ids))
	unique := ids[:0]
	for _, id := range ids {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
	}
	rows, err := client.Repository.Query().Where(repository.IDIn(unique...)).All(ctx)
	if err != nil {
		return nil
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.FullName
	}
	return out
}

// activeRepositoryIDs 返回未归档仓库的 ID 列表。
// repoIDSets 返回活跃/归档仓库 ID 集合：一次扫描分出两个集合，并经短 TTL 缓存
// 供列表/计数类查询复用（仓集合变化频率远低于列表查询频率）。缓存为 nil（测试直构
// 存储访问器）时等价于每次直查；repositoryStore 的写路径会使缓存即时失效。
// 事件类查询采用「排除归档」而非「仅含活跃」：repository_id 为空的孤儿事件保持可见，
// 避免历史数据因仓库行缺失而凭空消失。
func repoIDSets(ctx context.Context, client *entclient.Client, cache *ttlValueCache[cachedRepoIDs]) (cachedRepoIDs, error) {
	if sets, ok := cache.Get(); ok {
		return sets, nil
	}
	rows, err := client.Repository.Query().
		Where(visibleMonitorRepository).
		Select(repository.FieldID, repository.FieldIsArchived, repository.FieldFullName).
		All(ctx)
	if err != nil {
		return cachedRepoIDs{}, mapStoreError(err)
	}
	sets := cachedRepoIDs{names: make(map[string]string, len(rows))}
	for _, r := range rows {
		sets.names[r.ID] = r.FullName
		if r.IsArchived {
			sets.archived = append(sets.archived, r.ID)
		} else {
			sets.active = append(sets.active, r.ID)
		}
	}
	cache.Set(sets)
	return sets, nil
}

// activeRepositoryIDs 返回未归档仓库 ID 集合（缓存与排除语义见 repoIDSets）。
func activeRepositoryIDs(ctx context.Context, client *entclient.Client, cache *ttlValueCache[cachedRepoIDs]) ([]string, error) {
	sets, err := repoIDSets(ctx, client, cache)
	return sets.active, err
}

// archivedRepositoryIDs 返回已归档仓库 ID 集合（缓存与排除语义见 repoIDSets）。
func archivedRepositoryIDs(ctx context.Context, client *entclient.Client, cache *ttlValueCache[cachedRepoIDs]) ([]string, error) {
	sets, err := repoIDSets(ctx, client, cache)
	return sets.archived, err
}
