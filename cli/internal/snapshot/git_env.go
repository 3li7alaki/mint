package snapshot

import (
	"os"
	"path/filepath"
)

// GitEnv keeps object contents and ancestry independent of local Git rewrites.
func GitEnv() []string {
	// A child of the null device cannot exist, even in a maker-controlled repo.
	return append(os.Environ(), "GIT_NO_REPLACE_OBJECTS=1",
		"GIT_GRAFT_FILE="+filepath.Join(os.DevNull, "mint-grafts"))
}
