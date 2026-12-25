//go:build !windows

package app

var activeTaskMgrRunningName string

func maybeLaunchTaskMgrAlias() (bool, error) { return false, nil }

func prepareTaskMgrAliasForRestart(string) error { return nil }

func initTaskMgrResourcePath() {}
