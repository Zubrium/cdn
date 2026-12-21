// lint_core_boundary enforces one-way dependencies around Core and between
// engines. Core is reusable and engines interact through outer Presentation.
package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type module struct {
	dir  string
	path string
}

func main() {
	root, err := repositoryRoot()
	if err != nil {
		fail(err)
	}

	_, err = workspaceModules(root)
	if err != nil {
		fail(err)
	}
	localModules, err := repositoryModules(root)
	if err != nil {
		fail(err)
	}
	var violations []string
	violations = append(violations, checkPublishedCoreBoundary(root, localModules)...)
	violations = append(violations, checkModuleDependencyAllowlist(root, localModules)...)
	violations = append(violations, checkSourceModuleDependencies(root, localModules)...)

	violations = append(violations, checkRuntimeBusIsolation(root, localModules)...)
	violations = append(violations, checkStrictBoundaries(root, localModules)...)
	violations = append(violations, checkIsolationProfiles(root)...)

	if len(violations) > 0 {
		fmt.Fprintln(os.Stderr, "Architecture boundary violations:")
		for _, violation := range violations {
			fmt.Fprintf(os.Stderr, "  - %s\n", violation)
		}
		os.Exit(1)
	}
	fmt.Printf("Architecture boundaries OK: Core and module dependency graph, runtime bus and compiled profiles checked across %d repository-local Go modules.\n", len(localModules))
}

func repositoryRoot() (string, error) {
	current, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(current, "go.work")); err == nil {
			return current, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", fmt.Errorf("cannot locate repository root containing go.work")
		}
		current = parent
	}
}

func workspaceModules(root string) ([]module, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.work"))
	if err != nil {
		return nil, err
	}

	var paths []string
	inUseBlock := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.SplitN(line, "//", 2)[0])
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if inUseBlock {
			if fields[0] == ")" {
				inUseBlock = false
				continue
			}
			paths = append(paths, strings.Trim(fields[0], "\""))
			continue
		}
		if fields[0] != "use" {
			continue
		}
		if len(fields) > 1 && fields[1] == "(" {
			inUseBlock = true
			continue
		}
		if len(fields) > 1 {
			paths = append(paths, strings.Trim(fields[1], "\""))
		}
	}
	if inUseBlock {
		return nil, fmt.Errorf("unterminated use block in go.work")
	}

	modules := make([]module, 0, len(paths))
	seen := make(map[string]bool)
	for _, path := range paths {
		dir := path
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		dir, err = filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		if seen[dir] {
			return nil, fmt.Errorf("duplicate workspace module directory %s", relative(root, dir))
		}
		seen[dir] = true

		candidate, err := readModule(dir, root)
		if err != nil {
			return nil, err
		}
		modules = append(modules, candidate)
	}
	return modules, nil
}

func repositoryModules(root string) ([]module, error) {
	var modules []module
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path != root && (entry.Name() == ".git" || entry.Name() == ".codegraph" || entry.Name() == "node_modules" || entry.Name() == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Name() != "go.mod" {
			return nil
		}
		candidate, err := readModule(filepath.Dir(path), root)
		if err != nil {
			return err
		}
		modules = append(modules, candidate)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return modules, nil
}

func readModule(dir, root string) (module, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return module{}, err
	}
	goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return module{}, fmt.Errorf("read go.mod for %s: %w", relative(root, dir), err)
	}
	for _, line := range strings.Split(string(goMod), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			return module{dir: dir, path: strings.Trim(fields[1], "\"")}, nil
		}
	}
	return module{}, fmt.Errorf("missing module directive in %s/go.mod", relative(root, dir))
}

func moduleAt(modules []module, dir string) (module, bool) {
	dir, _ = filepath.Abs(dir)
	for _, candidate := range modules {
		if candidate.dir == dir {
			return candidate, true
		}
	}
	return module{}, false
}

func isEngineModule(modulePath string) bool {
	marker := "/engines/"
	index := strings.LastIndex(modulePath, marker)
	if index < 0 {
		return false
	}
	name := modulePath[index+len(marker):]
	return name != "" && !strings.Contains(name, "/")
}

func isWorkerModule(modulePath string) bool {
	marker := "/workers/"
	index := strings.LastIndex(modulePath, marker)
	return index >= 0 && modulePath[index+len(marker):] != "" && !strings.Contains(modulePath[index+len(marker):], "/")
}

func moduleDependencyAllowed(owner, dependency string) bool {
	const pkgModule = "github.com/Zubrium/cdn/pkg"
	const mainModule = "github.com/Zubrium/cdn/main"
	const coreModule = "github.com/Zubrium/core"
	if owner == mainModule {
		return true
	}
	if owner == dependency || owner == coreModule || owner == pkgModule {
		return false
	}
	if isEngineModule(owner) || isWorkerModule(owner) {
		return dependency == pkgModule
	}
	if isPresentationModule(owner) {
		return dependency == pkgModule || isPresentationModule(dependency)
	}
	return false
}

// Core is an external, version-pinned dependency. Only the composition root
// may import its public presentation capability.
func checkPublishedCoreBoundary(root string, modules []module) []string {
	const core = "github.com/Zubrium/core"
	const main = "github.com/Zubrium/cdn/main"
	var violations []string
	for _, owner := range modules {
		data, err := os.ReadFile(filepath.Join(owner.dir, "go.mod"))
		if err != nil {
			violations = append(violations, err.Error())
			continue
		}
		if owner.path != main && goModRequirePaths(data)[core] {
			violations = append(violations, fmt.Sprintf("%s/go.mod must access Core through the composition root", relative(root, owner.dir)))
		}
		err = walkGoFiles(owner.dir, true, func(path string, _ *ast.File, _ *token.FileSet, imports map[string]string) error {
			for _, imported := range imports {
				if hasModulePrefix(imported, core) && (owner.path != main || imported != core+"/presentation") {
					violations = append(violations, fmt.Sprintf("%s imports private or unscoped Core package %q", relative(root, path), imported))
				}
			}
			return nil
		})
		if err != nil {
			violations = append(violations, err.Error())
		}
	}
	return violations
}

func checkModuleDependencyAllowlist(root string, modules []module) []string {
	local := make(map[string]bool, len(modules))
	for _, candidate := range modules {
		local[candidate.path] = true
	}
	var violations []string
	for _, owner := range modules {
		if owner.path == "github.com/Zubrium/cdn/main" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(owner.dir, "go.mod"))
		if err != nil {
			violations = append(violations, fmt.Sprintf("read %s/go.mod for module dependency check: %v", relative(root, owner.dir), err))
			continue
		}
		for dependency := range goModRequirePaths(data) {
			if local[dependency] && !moduleDependencyAllowed(owner.path, dependency) {
				violations = append(violations, fmt.Sprintf("%s/go.mod requires forbidden module %q from %q", relative(root, owner.dir), dependency, owner.path))
			}
		}
	}
	sort.Strings(violations)
	return violations
}

func checkSourceModuleDependencies(root string, modules []module) []string {
	var violations []string
	for _, owner := range modules {
		if owner.path == "github.com/Zubrium/cdn/main" {
			continue
		}
		err := walkGoFiles(owner.dir, false, func(path string, file *ast.File, fset *token.FileSet, imports map[string]string) error {
			for _, importPath := range imports {
				for _, dependency := range modules {
					if dependency.path != owner.path && hasModulePrefix(importPath, dependency.path) && !moduleDependencyAllowed(owner.path, dependency.path) {
						violations = append(violations, fmt.Sprintf("%s imports forbidden module %q from %q; use the module's allowed contracts and DataBus boundary", relative(root, path), dependency.path, owner.path))
					}
				}
			}
			return nil
		})
		if err != nil {
			violations = append(violations, fmt.Sprintf("scan source dependencies for %s: %v", relative(root, owner.dir), err))
		}
	}
	sort.Strings(violations)
	return violations
}

func hasModulePrefix(importPath, modulePath string) bool {
	return importPath == modulePath || strings.HasPrefix(importPath, modulePath+"/")
}

// goModRequirePaths returns module paths from require directives only. Local
// replace directives are needed for standalone GOWORK=off builds and do not
// create a dependency edge, so they are intentionally ignored by boundary
// checks.
func goModRequirePaths(data []byte) map[string]bool {
	paths := make(map[string]bool)
	inRequire, inReplace := false, false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(strings.SplitN(raw, "//", 2)[0])
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if inReplace {
			if fields[0] == ")" {
				inReplace = false
			}
			continue
		}
		if inRequire {
			if fields[0] == ")" {
				inRequire = false
				continue
			}
			if len(fields) >= 2 {
				paths[strings.Trim(fields[0], "\"")] = true
			}
			continue
		}
		if fields[0] == "replace" {
			if len(fields) > 1 && fields[1] == "(" {
				inReplace = true
			}
			continue
		}
		if fields[0] == "require" {
			if len(fields) > 1 && fields[1] == "(" {
				inRequire = true
				continue
			}
			if len(fields) >= 2 {
				paths[strings.Trim(fields[1], "\"")] = true
			}
		}
	}
	return paths
}

func relative(root, path string) string {
	value, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(value)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "lint-core-boundary:", err)
	os.Exit(2)
}
