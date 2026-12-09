package service

import (
	"os"
	"path/filepath"
)

const (
	// appDirName is the directory of the app inside the Lima home. Lima takes every directory
	// there for an instance unless its name starts with "_" or "."; the directories it keeps for
	// itself (_config, _networks, _disks) start with "_" as well.
	appDirName         = "_desktop"
	clustersFileName   = "clusters.json"
	kubeconfigsDirName = "kubeconfigs"
)

// limaHome returns the directory Lima keeps its instances in, worked out the way Lima does it:
// $LIMA_HOME when that is set, ~/.lima otherwise.
func limaHome() (string, error) {
	if dir := os.Getenv("LIMA_HOME"); dir != "" {
		return filepath.Abs(dir)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".lima"), nil
}

// appDir returns the directory the app keeps its own files in: the settings, the cluster
// records and the exported kubeconfigs. It is inside the Lima home, next to the instances those
// files are about, and its path has no space in it, which the configuration directory of macOS
// has. The directory is created by whatever writes the first file to it.
//
// Versions up to 0.4.0 kept these files in the configuration directory of the system. They are
// left there and not read any more.
func appDir() (string, error) {
	home, err := limaHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, appDirName), nil
}
