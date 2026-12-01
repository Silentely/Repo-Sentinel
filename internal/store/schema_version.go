package store

import (
	"io/fs"
	"sort"
	"strings"

	"github.com/Silentely/Repo-Sentinel/migrations"
)

// LatestMigrationVersion 返回指定数据库方言内嵌迁移集合中的最新版本号。
func LatestMigrationVersion(dialectName string) string {
	dialectName = strings.TrimSpace(dialectName)
	if dialectName == "" {
		dialectName = "sqlite"
	}
	subFS, err := migrations.Dialect(dialectName)
	if err != nil {
		return ""
	}
	entries, err := fs.ReadDir(subFS, ".")
	if err != nil {
		return ""
	}
	var versions []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		ver := strings.TrimSuffix(name, ".sql")
		if idx := strings.IndexByte(ver, '_'); idx > 0 {
			ver = ver[:idx]
		}
		if ver != "" {
			versions = append(versions, ver)
		}
	}
	if len(versions) == 0 {
		return ""
	}
	sort.Strings(versions)
	return versions[len(versions)-1]
}
