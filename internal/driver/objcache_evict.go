package driver

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// defaultObjCacheBudget is the object cache size kept after a build when neither
// Options.ObjCacheMaxBytes nor LOWLIGHT_OBJ_CACHE_MAX_MB says otherwise.
const defaultObjCacheBudget int64 = 2 << 30 // 2 GiB

// objCacheEvictGrace protects recently used entries (and in-flight temp files) from
// eviction, so a concurrent build never loses an object it is about to link.
var objCacheEvictGrace = 10 * time.Minute

// objCacheBudget returns the byte budget for the object cache; <= 0 means unlimited.
func objCacheBudget(opts Options) int64 {
	if opts.ObjCacheMaxBytes != 0 {
		return opts.ObjCacheMaxBytes
	}
	if v := strings.TrimSpace(os.Getenv("LOWLIGHT_OBJ_CACHE_MAX_MB")); v != "" {
		if mb, err := strconv.ParseInt(v, 10, 64); err == nil {
			if mb <= 0 {
				return -1
			}
			return mb << 20
		}
	}
	return defaultObjCacheBudget
}

// touchObjCacheEntry marks a cache hit as recently used for LRU eviction.
func touchObjCacheEntry(path string) {
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

// evictObjCache removes least-recently-used `.o` entries from cacheDir until its total
// size fits budget. Entries in keep, entries used within objCacheEvictGrace, and young
// temp files are never removed; abandoned `.tmp-obj-*` files past the grace are.
func evictObjCache(cacheDir string, budget int64, keep []string) {
	if budget <= 0 {
		return
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	keepSet := make(map[string]bool, len(keep))
	for _, k := range keep {
		keepSet[filepath.Clean(k)] = true
	}
	type entry struct {
		path  string
		size  int64
		mtime time.Time
	}
	var cands []entry
	var total int64
	cutoff := time.Now().Add(-objCacheEvictGrace)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(cacheDir, e.Name())
		if strings.HasPrefix(e.Name(), ".tmp-obj-") {
			if info.ModTime().Before(cutoff) {
				_ = os.Remove(path)
			}
			continue
		}
		if !strings.HasSuffix(e.Name(), ".o") {
			continue
		}
		total += info.Size()
		if keepSet[path] || !info.ModTime().Before(cutoff) {
			continue
		}
		cands = append(cands, entry{path, info.Size(), info.ModTime()})
	}
	if total <= budget {
		return
	}
	sort.Slice(cands, func(i, j int) bool {
		if !cands[i].mtime.Equal(cands[j].mtime) {
			return cands[i].mtime.Before(cands[j].mtime)
		}
		return cands[i].path < cands[j].path
	})
	for _, c := range cands {
		if total <= budget {
			break
		}
		if os.Remove(c.path) == nil {
			total -= c.size
		}
	}
}
