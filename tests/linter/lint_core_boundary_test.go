package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestParseIsolationProfileSupportsCompiledProfiles(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"minimal", "full", "router", "development-fixtures"} {
		data, err := os.ReadFile(filepath.Join(root, "main", "profiles", name+".yaml"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		profile, err := parseIsolationProfile(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(profile.admin) == 0 || len(profile.public) == 0 && name != "minimal" && name != "development-fixtures" {
			t.Fatalf("%s: unexpected API selection %+v", name, profile)
		}
		if name == "development-fixtures" && !profile.devFixture {
			t.Fatal("development fixtures profile did not enable fixtures")
		}
		plan, err := isolationBuildPlan(profile)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if plan[0] != "core" {
			t.Fatalf("%s: plan starts with %q", name, plan[0])
		}
	}
}

func TestParseIsolationProfileRejectsDrift(t *testing.T) {
	for name, input := range map[string]string{
		"unknown key":     "version: 1\nengines: []\nworkers: []\napis:\n  admin: []\n  public: []\nextra: true\n",
		"missing version": "engines: []\nworkers: []\napis:\n  admin: []\n  public: []\n",
		"duplicate key":   "version: 1\nversion: 1\nengines: []\nworkers: []\napis:\n  admin: []\n  public: []\n",
		"unknown engine":  "version: 1\nengines: [missing]\nworkers: []\napis:\n  admin: []\n  public: []\n",
	} {
		t.Run(name, func(t *testing.T) {
			profile, err := parseIsolationProfile([]byte(input))
			if err == nil {
				if _, planErr := isolationBuildPlan(profile); planErr == nil {
					t.Fatal("invalid profile was accepted")
				}
			}
		})
	}
}

func TestGeneratedProfileExtraction(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "main", "internal", "composition", "profile_full_generated.go")
	generated, err := parseGeneratedProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	if generated.packageName != "composition" || generated.buildTag != "full && !devfixtures && !router" {
		t.Fatalf("unexpected generated header: %+v", generated)
	}
	if generated.devFixtures {
		t.Fatal("full profile unexpectedly enables development fixtures")
	}
	if !strings.Contains(strings.Join(generated.plan, ","), "engine.content") {
		t.Fatalf("full plan omitted Content: %v", generated.plan)
	}
	if !generated.imports["github.com/Zubrium/cdn/engines/content/presentation"] {
		t.Fatal("full profile did not import the Content facade")
	}
}

func TestPresentationModuleClassification(t *testing.T) {
	if !isPresentationModule("github.com/Zubrium/cdn/presentation/admin/content") {
		t.Fatal("outer presentation module was not classified")
	}
	if isPresentationModule("github.com/Zubrium/core/v3/presentation/lib") {
		t.Fatal("core presentation package must not be classified as an outer module")
	}
}

func TestGoModRequireIgnoresReplaceDirectives(t *testing.T) {
	data := []byte("module example\n\ngo 1.26\n\nrequire github.com/Zubrium/cdn/pkg v0.0.0\n\nreplace (\n\tgithub.com/Zubrium/core v0.0.0 => ../core\n\tgithub.com/Zubrium/cdn/pkg v0.0.0 => ../pkg\n)\n")
	paths := goModRequirePaths(data)
	if !paths["github.com/Zubrium/cdn/pkg"] {
		t.Fatal("require directive was not parsed")
	}
	if paths["github.com/Zubrium/core/v3"] {
		t.Fatal("local replace directive was mistaken for a dependency")
	}
}

func TestEngineModulesCannotDeclareCrossEngineDependencies(t *testing.T) {
	root := t.TempDir()
	formsDir := filepath.Join(root, "engines", "forms")
	loaderDir := filepath.Join(root, "engines", "loader")
	for dir, modulePath := range map[string]string{
		formsDir:  "github.com/Zubrium/cdn/engines/forms",
		loaderDir: "github.com/Zubrium/cdn/engines/loader",
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		contents := "module " + modulePath + "\n\ngo 1.26.4\n"
		if dir == formsDir {
			contents += "\nrequire github.com/Zubrium/cdn/engines/loader v0.0.0\n"
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	modules := []module{
		{dir: formsDir, path: "github.com/Zubrium/cdn/engines/forms"},
		{dir: loaderDir, path: "github.com/Zubrium/cdn/engines/loader"},
	}
	got := checkModuleDependencyAllowlist(root, modules)
	if len(got) != 1 || !strings.Contains(got[0], "engines/forms") || !strings.Contains(got[0], "engines/loader") {
		t.Fatalf("cross-engine module dependency was not rejected: %v", got)
	}
}

func TestSourceDependencyCheckerIncludesTestFiles(t *testing.T) {
	root := t.TempDir()
	formsDir := filepath.Join(root, "engines", "forms")
	loaderDir := filepath.Join(root, "engines", "loader")
	routerPresentationDir := filepath.Join(root, "presentation", "router")
	for _, dir := range []string{formsDir, loaderDir, routerPresentationDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fixtures := map[string]string{
		filepath.Join(formsDir, "cross_engine_test.go"):              "package forms\n\nimport _ \"github.com/Zubrium/cdn/engines/loader/presentation\"\n",
		filepath.Join(routerPresentationDir, "cross_engine_test.go"): "package router\n\nimport _ \"github.com/Zubrium/cdn/engines/loader/presentation\"\n",
	}
	for path, fixture := range fixtures {
		if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	modules := []module{
		{dir: formsDir, path: "github.com/Zubrium/cdn/engines/forms"},
		{dir: loaderDir, path: "github.com/Zubrium/cdn/engines/loader"},
		{dir: routerPresentationDir, path: "github.com/Zubrium/cdn/presentation/router"},
	}
	got := checkSourceModuleDependencies(root, modules)
	if len(got) != 2 {
		t.Fatalf("expected both engine and Presentation test imports to be rejected: %v", got)
	}
	for _, violation := range got {
		if !strings.Contains(violation, "cross_engine_test.go") {
			t.Fatalf("test source was not reported: %v", got)
		}
	}
}

func TestGlobalPresentationStateDetectorIsInstanceScoped(t *testing.T) {
	root := t.TempDir()
	for _, owner := range []string{"presentation/admin", "presentation/router"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(owner)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	global := `package router

import "sync"

var sharedMu sync.Mutex
`
	instance := `package router

import "sync"

type publisher struct {
	mu sync.Mutex
}
`
	if err := os.WriteFile(filepath.Join(root, "presentation", "router", "fixture.go"), []byte(global), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := checkGlobalPresentationState(root); len(got) != 1 || !strings.Contains(got[0], "presentation/router/fixture.go") {
		t.Fatalf("global mutex was not reported: %v", got)
	}
	if err := os.WriteFile(filepath.Join(root, "presentation", "router", "fixture.go"), []byte(instance), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := checkGlobalPresentationState(root); len(got) != 0 {
		t.Fatalf("instance-scoped mutex was reported: %v", got)
	}
}

func TestStrictBoundaryBaselineIsEmptyAfterMigration(t *testing.T) {
	if len(strictBoundaryBaseline) != 0 {
		t.Fatalf("strict boundary baseline still hides %d known debts", len(strictBoundaryBaseline))
	}
	got := strictViolation(nil, "unknown|debt", "new violation")
	if len(got) != 1 || !strings.Contains(got[0], "new violation") {
		t.Fatalf("new violation was hidden: %v", got)
	}
}

func TestRuntimeModulesUseDataBusInsteadOfImportingCore(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	coreModule := "github.com/Zubrium/core/v3"
	compositionModule := "github.com/Zubrium/cdn/main"
	for _, owner := range []string{"engines", "workers", "presentation", "pkg"} {
		base := filepath.Join(root, owner)
		if err := filepath.WalkDir(base, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || entry.Name() != "go.mod" {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			requires := goModRequirePaths(data)
			if requires[coreModule] || requires[compositionModule] {
				t.Errorf("%s declares Core/composition as a module dependency; depend on pkg/contracts and use DataBus through main", path)
			}
			return nil
		}); err != nil {
			t.Fatalf("scan %s module manifests: %v", owner, err)
		}
		err := filepath.WalkDir(base, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || filepath.Ext(path) != ".go" {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imported := range file.Imports {
				importPath, err := strconv.Unquote(imported.Path.Value)
				if err != nil {
					return err
				}
				if importPath == coreModule || strings.HasPrefix(importPath, coreModule+"/") || importPath == compositionModule || strings.HasPrefix(importPath, compositionModule+"/") {
					t.Errorf("%s imports Core/composition directly; depend on pkg/contracts and use DataBus through main", path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("scan %s: %v", owner, err)
		}
	}
}

func TestCoreDoesNotModelEngineOrWorkerComponents(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	forbidden := map[string]struct{}{
		"ComponentDescriptor": {}, "ComponentDescriptorProvider": {},
		"ComponentWorkerSet": {}, "WorkerCatalog": {}, "WorkerHandler": {},
		"WorkerRef": {}, "EngineIdentityCapability": {}, "EngineFilesCapability": {},
		"engineIdentityCapability": {}, "engineFilesCapability": {},
	}
	base, err := coreModuleDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(base, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Ext(path) != ".go" {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if !ok {
				return true
			}
			if _, prohibited := forbidden[identifier.Name]; prohibited {
				t.Errorf("%s models %s; Core must use generic DataBus operation and task contracts", path, identifier.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("scan Core sources: %v", err)
	}
}

func TestGeneratedDevelopmentFixturesReadsBooleanLiteral(t *testing.T) {
	source := "package composition\nfunc GeneratedDevelopmentFixtures() bool { return true }\n"
	file, err := parser.ParseFile(token.NewFileSet(), "generated.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Name.Name != "GeneratedDevelopmentFixtures" {
			continue
		}
		value, err := generatedBoolFromFunction(function)
		if err != nil || !value {
			t.Fatalf("boolean extraction = %t, %v", value, err)
		}
		return
	}
	t.Fatal("GeneratedDevelopmentFixtures declaration not found")
}
