package snapshot

import (
	"os"
	"path/filepath"
	"strconv"
)

// GitEnv keeps object contents and ancestry independent of local Git rewrites.
func GitEnv() []string {
	// A child of the null device cannot exist, even in a maker-controlled repo.
	env := append(os.Environ(), "GIT_NO_REPLACE_OBJECTS=1",
		"GIT_GRAFT_FILE="+filepath.Join(os.DevNull, "mint-grafts"),
		"GIT_SHALLOW_FILE="+filepath.Join(os.DevNull, "mint-shallow"))
	count, err := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT"))
	if os.Getenv("GIT_CONFIG_COUNT") != "" && (err != nil || count < 0) {
		// Let Git reject invalid inherited counts instead of silently dropping config.
		return env
	}
	index := strconv.Itoa(count)
	return append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(count+1),
		"GIT_CONFIG_KEY_"+index+"=core.commitGraph", "GIT_CONFIG_VALUE_"+index+"=false")
}
