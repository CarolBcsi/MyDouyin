package app

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"strings"

	"douyin/internal/atomicfile"
)

const (
	taskMgrAliasMetaFile   = ".mydouyin-taskmgr-alias.json"
	taskMgrAliasSourceEnv  = "MYDOUYIN_ALIAS_SOURCE"
	taskMgrAliasHopEnv     = "MYDOUYIN_ALIAS_HOP"
	taskMgrAliasCleanupEnv = "MYDOUYIN_ALIAS_CLEANUP"
	taskMgrAliasMaxHops    = 2
)

type taskMgrAliasMeta struct {
	SourceExe   string   `json:"sourceExe"`
	SourceSize  int64    `json:"sourceSize"`
	SourceMtime int64    `json:"sourceMtime"`
	ProcessName string   `json:"processName"`
	ExeName     string   `json:"exeName"`
	PrevExes    []string `json:"prevExes,omitempty"`
}

func appendUniqueAliasExe(list []string, name, skip string) []string {
	name = strings.TrimSpace(name)
	if name == "" || strings.EqualFold(name, skip) {
		return list
	}
	for _, existing := range list {
		if strings.EqualFold(existing, name) {
			return list
		}
	}
	return append(list, name)
}

func mergePrevAliasExes(oldMeta *taskMgrAliasMeta, newExeName string) []string {
	if oldMeta == nil {
		return nil
	}
	var prev []string
	for _, name := range oldMeta.PrevExes {
		prev = appendUniqueAliasExe(prev, name, newExeName)
	}
	prev = appendUniqueAliasExe(prev, oldMeta.ExeName, newExeName)
	return prev
}

type taskMgrAliasAction int

const (
	aliasActionRun taskMgrAliasAction = iota
	aliasActionRelaunchOriginal
	aliasActionMaterializeAndLaunch
)

type taskMgrAliasPlanInput struct {
	isDev          bool
	inTempDir      bool
	hop            int
	configuredName string
	curExe         string
	sourceExe      string
	sourceExists   bool
	sourceSize     int64
	sourceMtime    int64
	aliasDir       string
	meta           *taskMgrAliasMeta
}

type taskMgrAliasPlan struct {
	action      taskMgrAliasAction
	targetExe   string
	exeName     string
	processName string
	runningName string
	relaunchExe string
	staleExe    string
}

func normalizeAliasPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = strings.ReplaceAll(p, `\`, "/")
	return path.Clean(p)
}

func sameAliasPath(a, b string) bool {
	na, nb := normalizeAliasPath(a), normalizeAliasPath(b)
	return na != "" && strings.EqualFold(na, nb)
}

func aliasPathBase(p string) string {
	norm := normalizeAliasPath(p)
	if norm == "" || norm == "." || norm == "/" {
		return ""
	}
	return path.Base(norm)
}

func aliasPathDir(p string) string {
	norm := normalizeAliasPath(p)
	if norm == "" || norm == "." || norm == "/" {
		return ""
	}
	return path.Dir(norm)
}

func isInTempDir(p string) bool {
	tmp := strings.TrimSpace(os.TempDir())
	if tmp == "" || strings.TrimSpace(p) == "" {
		return false
	}
	np := normalizeAliasPath(p)
	nt := strings.TrimRight(normalizeAliasPath(tmp), "/")
	return nt != "" && (strings.EqualFold(np, nt) || strings.HasPrefix(strings.ToLower(np), strings.ToLower(nt)+"/"))
}

func planTaskMgrAlias(in taskMgrAliasPlanInput) taskMgrAliasPlan {
	configured := normalizeTaskMgrName(in.configuredName)
	runningAliasName := ""
	if in.meta != nil && in.meta.ExeName != "" && in.aliasDir != "" {
		if sameAliasPath(in.curExe, filepath.Join(in.aliasDir, in.meta.ExeName)) {
			runningAliasName = normalizeTaskMgrName(in.meta.ProcessName)
		}
	}
	if in.isDev || in.inTempDir || strings.TrimSpace(in.curExe) == "" || strings.TrimSpace(in.sourceExe) == "" {
		return taskMgrAliasPlan{action: aliasActionRun}
	}
	if in.hop >= taskMgrAliasMaxHops {
		return taskMgrAliasPlan{action: aliasActionRun, runningName: runningAliasName}
	}

	isManagedAlias := !sameAliasPath(in.curExe, in.sourceExe)
	if configured == "" {
		if isManagedAlias && in.sourceExists {
			return taskMgrAliasPlan{
				action:      aliasActionRelaunchOriginal,
				relaunchExe: in.sourceExe,
			}
		}
		var staleExe string
		if in.meta != nil && in.meta.ExeName != "" && in.aliasDir != "" {
			oldExe := filepath.Join(in.aliasDir, in.meta.ExeName)
			if !sameAliasPath(oldExe, in.curExe) && !sameAliasPath(oldExe, in.sourceExe) {
				staleExe = oldExe
			}
		}
		return taskMgrAliasPlan{
			action:      aliasActionRun,
			runningName: runningAliasName,
			staleExe:    staleExe,
		}
	}

	if strings.TrimSpace(in.aliasDir) == "" {
		return taskMgrAliasPlan{action: aliasActionRun, runningName: runningAliasName}
	}

	exeName := taskMgrDisguise{ProcessName: configured}.exeFilename(aliasPathBase(in.sourceExe))
	targetExe := filepath.Join(in.aliasDir, exeName)

	var staleExe string
	if in.meta != nil && in.meta.ExeName != "" {
		prevExe := filepath.Join(in.aliasDir, in.meta.ExeName)
		if !sameAliasPath(prevExe, targetExe) && !sameAliasPath(prevExe, in.curExe) && !sameAliasPath(prevExe, in.sourceExe) {
			staleExe = prevExe
		}
	}

	metaMatches := in.meta != nil &&
		sameAliasPath(in.meta.SourceExe, in.sourceExe) &&
		in.meta.SourceSize == in.sourceSize &&
		in.meta.SourceMtime == in.sourceMtime &&
		in.meta.ProcessName == configured &&
		strings.EqualFold(in.meta.ExeName, exeName)

	if sameAliasPath(in.curExe, targetExe) && metaMatches {
		return taskMgrAliasPlan{
			action:      aliasActionRun,
			targetExe:   targetExe,
			exeName:     exeName,
			processName: configured,
			runningName: configured,
			staleExe:    staleExe,
		}
	}

	if !in.sourceExists {
		return taskMgrAliasPlan{
			action:      aliasActionRun,
			runningName: runningAliasName,
		}
	}

	return taskMgrAliasPlan{
		action:      aliasActionMaterializeAndLaunch,
		targetExe:   targetExe,
		exeName:     exeName,
		processName: configured,
		staleExe:    staleExe,
	}
}

func taskMgrAliasDir(sourceExe string) string {
	dir := filepath.Dir(sourceExe)
	if dir != "" && dir != "." && !isReadOnlyInstallDir(dir) && portableDirWritable(dir) {
		return dir
	}
	cacheBase, err := appUserCacheDir()
	if err != nil || strings.TrimSpace(cacheBase) == "" {
		return ""
	}
	fallback := filepath.Join(cacheBase, "Douyin", "taskmgr-alias")
	if !portableDirWritable(fallback) {
		return ""
	}
	return fallback
}

func readConfiguredTaskMgrName(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var raw struct {
		TaskMgrName string `json:"taskMgrName"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return ""
	}
	return normalizeTaskMgrName(raw.TaskMgrName)
}

func readTaskMgrAliasMeta(dir string) *taskMgrAliasMeta {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(dir, taskMgrAliasMetaFile))
	if err != nil {
		return nil
	}
	var meta taskMgrAliasMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return nil
	}
	return &meta
}

func writeTaskMgrAliasMeta(dir string, meta taskMgrAliasMeta) error {
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(dir, taskMgrAliasMetaFile), b, 0o644)
}

func resolveTaskMgrSourceExe(curExe string) string {
	if envSrc := strings.TrimSpace(os.Getenv(taskMgrAliasSourceEnv)); envSrc != "" {
		return envSrc
	}
	if curExe == "" {
		return ""
	}
	dir := filepath.Dir(curExe)
	if meta := readTaskMgrAliasMeta(dir); meta != nil && strings.TrimSpace(meta.SourceExe) != "" && meta.ExeName != "" {
		if sameAliasPath(curExe, filepath.Join(dir, meta.ExeName)) {
			return meta.SourceExe
		}
	}
	return curExe
}

func buildChildEnv(base []string, set map[string]string, unset []string) []string {
	drop := make(map[string]struct{}, len(set)+len(unset))
	for k := range set {
		drop[strings.ToUpper(k)] = struct{}{}
	}
	for _, k := range unset {
		drop[strings.ToUpper(k)] = struct{}{}
	}
	out := make([]string, 0, len(base)+len(set))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok {
			if _, skip := drop[strings.ToUpper(k)]; skip {
				continue
			}
		}
		out = append(out, kv)
	}
	for k, v := range set {
		out = append(out, k+"="+v)
	}
	return out
}
