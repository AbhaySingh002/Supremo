package hostexec

import (
	"os"
	"strconv"
)

// GitEnvironment returns settings that stop git from starting programs named
// in a repository's own configuration, or from using a bare repository that
// was planted inside a folder. Filters (filter.<name>.clean) cannot be turned
// off this way, so git must not read a folder the user has not trusted.
func GitEnvironment() []string {
	count, _ := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT")) // keep the user's own
	var environment []string
	for _, setting := range [][2]string{{"core.fsmonitor", "false"}, {"core.hooksPath", os.DevNull}, {"safe.bareRepository", "explicit"}} {
		index := strconv.Itoa(count)
		environment = append(environment, "GIT_CONFIG_KEY_"+index+"="+setting[0], "GIT_CONFIG_VALUE_"+index+"="+setting[1])
		count++
	}
	return append(environment, "GIT_CONFIG_COUNT="+strconv.Itoa(count), "GIT_PAGER=cat")
}
