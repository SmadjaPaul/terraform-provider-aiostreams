package toolchain

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Security floors proven by the PLT-882 qualification (govulncheck reachability
// analysis on the provider code and on the provider binary).
//
//   - the standard library fix of the net/http advisories lands in Go 1.26.12;
//   - GO-2026-7051 (IDNA), GO-2026-7052 (HTTP/2 trailers), GO-2026-6617,
//     GO-2026-6612, GO-2026-6611, GO-2026-6603 and GO-2026-5026 are fixed in
//     golang.org/x/net v0.64.0;
//   - GO-2026-5970 is fixed in golang.org/x/text v0.39.0;
//   - GO-2026-6443, GO-2026-6348, GO-2026-6061 and GO-2026-4762 are fixed in
//     google.golang.org/grpc v1.83.2.
//
// The floors are lower bounds: a newer patch release stays acceptable.
const (
	minimumGoVersion    = "1.26.12"
	minimumXNetVersion  = "0.64.0"
	minimumXTextVersion = "0.39.0"
	minimumGRPCVersion  = "1.83.2"
)

func readRepositoryFile(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(repositoryRoot(), name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// numericVersion keeps the dotted numeric prefix of a version, dropping the
// "v" prefix and any pre-release suffix.
func numericVersion(version string) []int {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if cut := strings.IndexAny(version, "-+"); cut >= 0 {
		version = version[:cut]
	}
	parts := strings.Split(version, ".")
	numbers := make([]int, 0, len(parts))
	for _, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil {
			return numbers
		}
		numbers = append(numbers, number)
	}
	return numbers
}

// atLeast reports whether version is greater than or equal to floor.
func atLeast(version, floor string) bool {
	got, want := numericVersion(version), numericVersion(floor)
	for i := range want {
		digit := 0
		if i < len(got) {
			digit = got[i]
		}
		if digit != want[i] {
			return digit > want[i]
		}
	}
	return true
}

// goDirective reads the `go` directive of go.mod, the authority for the
// toolchain of this repository.
func goDirective(t *testing.T) string {
	t.Helper()
	for _, line := range strings.Split(readRepositoryFile(t, "go.mod"), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "go" {
			return fields[1]
		}
	}
	t.Fatal("go.mod has no go directive")
	return ""
}

// moduleVersion reads the version selected for a module in go.mod.
func moduleVersion(t *testing.T, path string) string {
	t.Helper()
	fields := strings.Fields(readRepositoryFile(t, "go.mod"))
	for i, field := range fields {
		if field == path && i+1 < len(fields) {
			return fields[i+1]
		}
	}
	t.Fatalf("go.mod does not require %s", path)
	return ""
}

// requireAtLeast fails when a version stays below its security floor.
func requireAtLeast(t *testing.T, name, version, floor string) {
	t.Helper()
	if !atLeast(version, floor) {
		t.Errorf("%s %s is below the security floor %s", name, version, floor)
	}
}

// The provider is built and tested with the local toolchain only
// (GOTOOLCHAIN=local), so the standard library carries the net/http fixes only
// from this version on.
func TestGoDirectiveMeetsTheSecurityFloor(t *testing.T) {
	version := goDirective(t)
	requireAtLeast(t, "go.mod go directive", version, minimumGoVersion)
}

// The dependencies reached by the provider code carry their own fixes.
func TestReachableDependenciesMeetTheSecurityFloor(t *testing.T) {
	for _, dependency := range []struct {
		path  string
		floor string
	}{
		{"golang.org/x/net", minimumXNetVersion},
		{"golang.org/x/text", minimumXTextVersion},
		{"google.golang.org/grpc", minimumGRPCVersion},
	} {
		version := moduleVersion(t, dependency.path)
		requireAtLeast(t, dependency.path, version, dependency.floor)
		if !goSumHolds(t, dependency.path, version) {
			t.Errorf("go.sum does not hold the archive of %s %s", dependency.path, version)
		}
	}
}

// goSumHolds reports whether go.sum verifies the archive of a module version.
func goSumHolds(t *testing.T, path, version string) bool {
	t.Helper()
	prefix := path + " " + version + " h1:"
	for _, line := range strings.Split(readRepositoryFile(t, "go.sum"), "\n") {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// The toolchain pins follow go.mod: mise installs the locked Go, the pod setup
// script reads the same lock and the CI reads go.mod through go-version-file.
func TestToolchainPinsFollowGoMod(t *testing.T) {
	version := goDirective(t)

	toml := readRepositoryFile(t, "mise.toml")
	tool := regexp.MustCompile(`(?m)^go\s*=\s*"([^"]+)"`).FindStringSubmatch(toml)
	if tool == nil {
		t.Fatal("mise.toml does not pin a Go tool")
	}
	if tool[1] != version {
		t.Errorf("mise.toml pins go %s but go.mod requires %s", tool[1], version)
	}

	lock := readRepositoryFile(t, "mise.lock")
	locked := regexp.MustCompile(`(?m)^version\s*=\s*"([^"]+)"`).FindStringSubmatch(lock)
	if locked == nil {
		t.Fatal("mise.lock does not pin a Go version")
	}
	if locked[1] != version {
		t.Errorf("mise.lock pins go %s but go.mod requires %s", locked[1], version)
	}
	for _, match := range regexp.MustCompile(`url = "([^"]+)"`).FindAllStringSubmatch(lock, -1) {
		if !strings.Contains(match[1], "go"+version+".") {
			t.Errorf("mise.lock serves %s but go.mod requires %s", match[1], version)
		}
	}
}
