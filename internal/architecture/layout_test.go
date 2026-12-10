package architecture_test

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func TestMonitoringUsesLayeredSourceLayout(t *testing.T) {
	root := repositoryRoot(t)
	for _, required := range []string{"cmd/monitoring-server", "deploy/private-local/observability", "frontend/src", "internal/application/monitoring", "internal/assembly/module", "internal/assembly/saas", "internal/infrastructure/observability", "internal/transport/http/module", "internal/transport/http/saas", "module"} {
		if info, err := os.Stat(filepath.Join(root, required)); err != nil || !info.IsDir() {
			t.Errorf("required Monitoring boundary %q is missing", required)
		}
	}
	for _, forbidden := range []string{"application", "server", "domain", "infrastructure", "contract", "model", "repository", "service"} {
		if _, err := os.Stat(filepath.Join(root, forbidden)); !os.IsNotExist(err) {
			t.Errorf("legacy or unsupported top-level package %q must not exist", forbidden)
		}
	}
}

func TestRepositoryAndAssemblyExposeOnlyCanonicalEntrypoints(t *testing.T) {
	root := repositoryRoot(t)
	rootEntries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	rootAllowed := map[string]bool{"cmd": true, "deploy": true, "docs": true, "frontend": true, "internal": true, "module": true, "saas": true}
	for _, entry := range rootEntries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if !rootAllowed[entry.Name()] {
			t.Errorf("unreviewed Monitoring root directory %q", entry.Name())
		}
	}
	assemblyEntries, err := os.ReadDir(filepath.Join(root, "internal", "assembly"))
	if err != nil {
		t.Fatal(err)
	}
	assemblyAllowed := map[string]bool{"module": true, "saas": true}
	for _, entry := range assemblyEntries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if !entry.IsDir() || !assemblyAllowed[entry.Name()] {
			t.Errorf("internal/assembly contains non-deployment entry %q", entry.Name())
		}
	}
}

func TestPublicPackagesRemainThinFacades(t *testing.T) {
	root := repositoryRoot(t)
	for _, name := range []string{"module", "saas"} {
		entries, err := os.ReadDir(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".go" || strings.HasSuffix(entry.Name(), "_test.go") || entry.Name() == "module.go" || entry.Name() == "server.go" {
				continue
			}
			t.Errorf("public %s package must remain a thin facade; unexpected production file %q", name, entry.Name())
		}
	}
}

func TestMonitoringProductionDependenciesExcludeRuntimeAndPlane(t *testing.T) {
	root := repositoryRoot(t)
	// This test inspects dependency ownership; it is not a tagged-dependency
	// compilation test. -e keeps the package graph inspectable while a new
	// Foundation package is being developed locally ahead of its next tag.
	// TestMonitoringUsesTaggedDependencies independently rejects replace/local
	// path dependencies in the committed module definition.
	command := exec.Command("go", "list", "-e", "-json", "./...")
	command.Dir = root
	command.Env = append(os.Environ(), "GOWORK=off")
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(output)
	for {
		var pkg struct {
			GoFiles    []string
			ImportPath string
			Imports    []string
		}
		if err := decoder.Decode(&pkg); err != nil {
			if err == io.EOF {
				break
			}
			t.Fatal(err)
		}
		for _, imported := range pkg.Imports {
			if imported == "github.com/domainry/domainry-runtime" || strings.HasPrefix(imported, "github.com/domainry/domainry-runtime/") || imported == "github.com/domainry/domainry-plane" || strings.HasPrefix(imported, "github.com/domainry/domainry-plane/") {
				t.Errorf("%s imports forbidden host implementation %s", pkg.ImportPath, imported)
			}
		}
	}
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestMonitoringUsesTaggedDependencies(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(repositoryRoot(t), "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), "replace ") || strings.Contains(string(content), "../domainry-") {
		t.Fatal("Monitoring must consume released module tags, not local directory replacements")
	}
}

func TestMonitoringPersistenceOwnsOnlyOperatorState(t *testing.T) {
	root := repositoryRoot(t)
	for _, forbidden := range []string{
		"internal/persistence", "internal/repository", "internal/migration", "migrations",
	} {
		if _, err := os.Stat(filepath.Join(root, forbidden)); !os.IsNotExist(err) {
			t.Errorf("Monitoring must not own persistence boundary %q", forbidden)
		}
	}
	infrastructureEntries, err := os.ReadDir(filepath.Join(root, "internal", "infrastructure"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range infrastructureEntries {
		if !entry.IsDir() || (entry.Name() != "observability" && entry.Name() != "persistence") {
			t.Errorf("Monitoring infrastructure may contain only observability and operator-state persistence adapters; found %q", entry.Name())
		}
	}
	persistenceEntries, err := os.ReadDir(filepath.Join(root, "internal", "infrastructure", "persistence"))
	if err != nil {
		t.Fatal(err)
	}
	allowedPersistenceDirectories := map[string]bool{"base": true, "database": true, "driver": true, "mysql": true, "postgres": true, "sqlite": true}
	for _, entry := range persistenceEntries {
		if entry.IsDir() && !allowedPersistenceDirectories[entry.Name()] {
			t.Errorf("Monitoring persistence contains an unreviewed boundary %q", entry.Name())
		}
	}
	for _, required := range []string{"base", "database/operatorstate", "database/schema", "driver", "mysql", "postgres", "sqlite"} {
		if info, statErr := os.Stat(filepath.Join(root, "internal", "infrastructure", "persistence", required)); statErr != nil || !info.IsDir() {
			t.Errorf("Monitoring owned persistence boundary %q is missing", required)
		}
	}
	schemaSource, err := os.ReadFile(filepath.Join(root, "internal", "infrastructure", "persistence", "database", "schema", "schema.go"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(schemaSource)
	for _, required := range []string{"_monitor_incidents", "_monitor_incident_notes", "_monitor_maintenance_windows", "_monitor_trace_feedback", "_monitor_evaluation_cases"} {
		if !strings.Contains(source, `= "`+required+`"`) {
			t.Errorf("operator state schema is missing %s", required)
		}
	}
	for _, forbidden := range []string{"_monitor_metrics", "_monitor_traces", "_monitor_logs", "owner_snapshots", "business_state", "prometheus_samples", "tempo_spans", "loki_entries"} {
		if strings.Contains(strings.ToLower(source), forbidden) {
			t.Errorf("operator state persistence must not copy telemetry or Owner business state: %s", forbidden)
		}
	}
	for _, file := range []string{"store.go", "trace_curation.go"} {
		storeSource, readErr := os.ReadFile(filepath.Join(root, "internal", "infrastructure", "persistence", "database", "operatorstate", file))
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, rawSQL := range []string{"`SELECT ", "`INSERT ", "`UPDATE ", "`DELETE ", "`CREATE "} {
			if strings.Contains(string(storeSource), rawSQL) {
				t.Errorf("operator-state Store %s bypasses domainry-orm with %q", file, rawSQL)
			}
		}
	}
	content, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	directORM := false
	for _, line := range strings.Split(string(content), "\n") {
		if strings.Contains(line, "github.com/domainry/domainry-orm") && !strings.Contains(line, "// indirect") {
			directORM = true
		}
	}
	if !directORM {
		t.Fatal("Monitoring source-owned operator state must directly depend on domainry-orm")
	}
	command := exec.Command("go", "list", "-f", `{{.ImportPath}} {{join .Imports " "}}`, "./...")
	command.Dir = root
	command.Env = append(os.Environ(), "GOWORK=off")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("inspect Monitoring production imports: %v: %s", err, output)
	}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		for _, imported := range fields[1:] {
			if imported == "github.com/domainry/domainry-orm" || strings.HasPrefix(imported, "github.com/domainry/domainry-orm/") {
				if !strings.Contains(fields[0], "/internal/infrastructure/persistence") {
					t.Fatalf("Monitoring package %s imports persistence dependency outside the owned persistence boundary: %s", fields[0], imported)
				}
			}
		}
	}
}
