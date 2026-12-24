package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"douyin/internal/companion"
	"douyin/internal/hub"
	"douyin/internal/plugin"
)

// companionPushTimeout leaves room for a companion on a slow NAS to compile
// the plugins it is sent.
const companionPushTimeout = 90 * time.Second

// companionPushFiles are what a push sends: what this computer exports to a
// TV, and the plugins installed on it.
func companionPushFiles(ctx context.Context, pluginIDs []string, reg *plugin.Registry) ([]companion.File, error) {
	exp, err := companionExportWithPlugins(ctx, []string{companion.PartConfig, companion.PartSessions, companion.PartComic}, pluginIDs)
	if err != nil {
		return nil, err
	}
	files := exp.Files
	if reg == nil {
		return files, nil
	}
	bundles, err := reg.ExportExternal()
	if err != nil {
		return nil, err
	}
	for _, b := range bundles {
		dir := "Douyin/plugins/" + b.ID + "/"
		files = append(files, companion.File{Path: dir + "manifest.json", Data: b.ManifestJSON})
		for name, data := range b.Files {
			files = append(files, companion.File{Path: dir + name, Data: data})
		}
	}
	return files, nil
}

func companionPush(ctx context.Context, client *companion.Client, pluginIDs []string, reg *plugin.Registry, history []hub.Item) (companion.ImportResult, error) {
	info, err := client.Ping(ctx)
	if err != nil {
		return companion.ImportResult{}, err
	}
	if !slices.Contains(info.Capabilities, companion.CapImport) {
		return companion.ImportResult{}, errors.New("这台伴侣不接收推送，请先把 NAS 伴侣升级到新版")
	}
	files, err := companionPushFiles(ctx, pluginIDs, reg)
	if err != nil {
		return companion.ImportResult{}, err
	}
	res, err := client.Import(ctx, files)
	if err != nil {
		return res, err
	}
	_, err = client.SyncHistory(ctx, history)
	return res, err
}

func companionPushSummary(res companion.ImportResult) string {
	if len(res.Skipped) > 0 {
		return fmt.Sprintf("已推送 %d 项到伴侣，%d 项未采用", len(res.Applied), len(res.Skipped))
	}
	return fmt.Sprintf("已推送 %d 项到伴侣", len(res.Applied))
}

// companionClientPush sends this computer's plugins, their settings, sign-ins
// and the settings it shares to the paired companion, which merges them into
// its own. With andPull it then takes the merged result back (双向同步).
func (a *app) companionClientPush(andPull bool) {
	if a.comp.cli.syncing {
		return
	}
	client := a.ensureCompanionClient()
	peer, paired := client.Paired()
	if !paired {
		a.toast = "还没有配对外部伴侣"
		return
	}
	a.saveSettings()
	if err := a.flushSettings(); err != nil {
		a.toast = "推送失败：" + err.Error()
		return
	}
	for _, p := range a.plugins {
		if p != nil && p.hist != nil {
			_ = p.hist.Flush()
		}
	}
	ids, reg := a.pluginIDs(), a.pluginReg
	var history []hub.Item
	if a.hub != nil {
		history = a.hub.Recent(0)
	}
	a.comp.cli.syncing = true
	a.comp.cli.lastErr = ""
	a.comp.cli.syncSeq++
	seq := a.comp.cli.syncSeq
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), companionPushTimeout)
		defer cancel()
		res, err := companionPush(ctx, client, ids, reg, history)
		var fetched fetchedCompanionBundle
		if err == nil && andPull {
			fetched, err = fetchCompanionBundle(ctx, client, peer, history)
		}
		a.post(func() {
			a.comp.cli.syncing = false
			if a.comp.cli.client != client || a.comp.cli.syncSeq != seq {
				return
			}
			var msgs []string
			if res.Applied != nil {
				msgs = append(msgs, companionPushSummary(res))
			}
			if err == nil && andPull {
				var pulled companionClientSyncResult
				if pulled, err = a.applyFetchedCompanionBundle(fetched); err == nil {
					msgs = append(msgs, pulled.summary())
				}
			}
			a.comp.cli.lastSyncMsg = strings.Join(msgs, "；")
			a.toast = a.comp.cli.lastSyncMsg
			if err != nil {
				a.comp.cli.lastErr = onOff(andPull, "双向同步失败：", "推送失败：") + err.Error()
				a.toast = a.comp.cli.lastErr
			}
		})
	}()
}
