package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/getkin/kin-openapi/openapi3"
)

// The documentation is written by hand. These tests check that nothing is
// missing and that no link leads nowhere, not that the texts are right.

const root = "../.."

func readDoc(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// files lists the files below a directory of the project with an extension.
func files(t *testing.T, dir, ext string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ext) {
			name, relErr := filepath.Rel(root, path)
			found, err = append(found, name), relErr
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func description(t *testing.T) *openapi3.T {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromFile(filepath.Join(root, "api/openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestEveryOperationIsDocumented(t *testing.T) {
	var reference strings.Builder
	for _, name := range files(t, "docs/api", ".md") {
		reference.WriteString(readDoc(t, name))
	}
	all := reference.String()
	overview := strings.Split(readDoc(t, "docs/api/README.md"), "\n")

	for path, item := range description(t).Paths.Map() {
		for method, op := range item.Operations() {
			id := op.OperationID
			if !strings.Contains(all, "\n## "+id+"\n") {
				t.Errorf("%s has no section", id)
			}
			permission, _ := op.Extensions["x-permission"].(string)
			i := slices.IndexFunc(overview, func(line string) bool { return strings.Contains(line, "["+id+"](") })
			switch {
			case i < 0:
				t.Errorf("%s is not in the overview", id)
			case !strings.Contains(overview[i], "`"+method+" "+path+"`"):
				t.Errorf("%s: overview does not say %s %s", id, method, path)
			case permission != "" && !strings.Contains(overview[i], "`"+permission+"`"):
				t.Errorf("%s: overview does not say %s", id, permission)
			}
		}
	}
}

func TestEverySettingIsDocumented(t *testing.T) {
	doc := readDoc(t, "docs/configuration.md")
	schemas := description(t).Components.Schemas
	for name := range schemas["SettingsUpdate"].Value.Properties {
		if !strings.Contains(doc, "| `"+name+"` |") {
			t.Error("setting", name)
		}
	}
	for name := range schemas["StreamUpdate"].Value.Properties {
		if !strings.Contains(doc, "`"+name+"`") {
			t.Error("stream field", name)
		}
	}
}

func TestEveryCommandIsDocumented(t *testing.T) {
	doc := readDoc(t, "docs/cli.md")
	for _, cmd := range commands() {
		// The name has to end there: "keys list" is not "keys listing".
		if !regexp.MustCompile(`tonveil ` + regexp.QuoteMeta(cmd.name()) + "(\\s|`|$)").MatchString(doc) {
			t.Error("command", cmd.name())
		}
		for _, flag := range cmd.flags {
			if !regexp.MustCompile(`--` + flag + `\b`).MatchString(doc) {
				t.Error("option", cmd.name(), flag)
			}
		}
	}
}

func TestEveryVariableIsDocumented(t *testing.T) {
	doc := readDoc(t, "docs/configuration.md")
	used := map[string]bool{}
	collect := func(name string, pattern *regexp.Regexp) {
		for _, match := range pattern.FindAllStringSubmatch(readDoc(t, name), -1) {
			used[match[1]] = true
		}
	}
	read := regexp.MustCompile(`(?:getenv|os\.Getenv)\("([A-Z_]+)"`)
	for _, name := range slices.Concat(files(t, "cmd", ".go"), files(t, "pkg", ".go")) {
		if !strings.HasSuffix(name, "_test.go") {
			collect(name, read)
		}
	}
	collect("docker-compose.yml", regexp.MustCompile(`\$\{([A-Z_]+)`))
	collect(".env.example", regexp.MustCompile(`(?m)^([A-Z_]+)=`))
	// Passed on to pg_dump, not a setting of Tonveil.
	delete(used, "PATH")
	if len(used) < 15 {
		t.Fatal("found only", used)
	}
	for name := range used {
		if !strings.Contains(doc, "| `"+name+"` |") {
			t.Error("variable", name)
		}
	}
}

// anchor is the name GitHub gives a heading.
func anchor(heading string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ':
			return '-'
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			return unicode.ToLower(r)
		}
		return -1
	}, strings.TrimSpace(heading))
}

var (
	fenced   = regexp.MustCompile("(?ms)^[ \t]*```.*?^[ \t]*```")
	headings = regexp.MustCompile(`(?m)^#{1,6} +(.+)$`)
	links    = regexp.MustCompile(`\]\(([^)\s]+)\)`)
)

func TestLinks(t *testing.T) {
	for _, name := range append(files(t, "docs", ".md"), "README.md") {
		for _, match := range links.FindAllStringSubmatch(fenced.ReplaceAllString(readDoc(t, name), ""), -1) {
			target := match[1]
			if strings.Contains(target, "://") {
				continue
			}
			file, fragment, _ := strings.Cut(target, "#")
			if file == "" {
				file = name
			} else {
				file = filepath.Join(filepath.Dir(name), file)
			}
			if _, err := os.Stat(filepath.Join(root, file)); err != nil {
				t.Errorf("%s: %s does not exist", name, target)
				continue
			}
			if fragment == "" {
				continue
			}
			found := slices.ContainsFunc(headings.FindAllStringSubmatch(fenced.ReplaceAllString(readDoc(t, file), ""), -1),
				func(h []string) bool { return anchor(h[1]) == fragment })
			if !found {
				t.Errorf("%s: no heading for %s", name, target)
			}
		}
	}
}

// What scripts/publish-files.sh puts together is read by people who only have
// the image: nothing in it may rely on the sources.
func TestPublishedFilesStandAlone(t *testing.T) {
	target := t.TempDir()
	script := filepath.Join(root, "scripts/publish-files.sh")
	if out, err := exec.Command("sh", script, target).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	forbidden := []string{"cmd/", "pkg/", "go build", "git clone", "git log", "--build", "DEVELOPMENT.md"}
	err := filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(target, path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, ".go") {
			t.Error("source file", name)
		}
		for _, text := range forbidden {
			if strings.Contains(string(data), text) {
				t.Errorf("%s mentions %q", name, text)
			}
		}
		if !strings.HasSuffix(name, ".md") {
			return nil
		}
		for _, match := range links.FindAllStringSubmatch(fenced.ReplaceAllString(string(data), ""), -1) {
			file, _, _ := strings.Cut(match[1], "#")
			if file == "" || strings.Contains(file, "://") {
				continue
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(path), file)); err != nil {
				t.Errorf("%s: %s is not published", name, match[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
