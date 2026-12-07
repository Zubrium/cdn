//go:build website_acceptance
// +build website_acceptance

package application_test

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var websiteScenarioIDs = map[string]struct{}{
	"E2E-FEATURE-PROVIDER-001": {},
	"WEB-001":              {},
	"WEB-002":              {},
	"WEB-003":              {},
	"WEB-004":              {},
	"WEB-005":              {},
	"WEB-006":              {},
	"WEB-007":              {},
	"WEB-008":              {},
	"WEB-009":              {},
	"WEB-010":              {},
	"WEB-011":              {},
	"WEB-012":              {},
	"WEB-013":              {},
	"WEB-014":              {},
	"WEB-015":              {},
	"WEB-016":              {},
	"WEB-017":              {},
	"WEB-018":              {},
	"WEB-019":              {},
	"WEB-020":              {},
	"WEB-021":              {},
	"WEB-022":              {},
	"WEB-023":              {},
	"WEB-024":              {},
	"WEB-025":              {},
	"WEB-026":              {},
	"WEB-027":              {},
	"WEB-028":              {},
	"WEB-029":              {},
	"WEB-030":              {},
	"WEB-031":              {},
	"WEB-032":              {},
	"WEB-033":              {},
	"WEB-034":              {},
	"WEB-035":              {},
	"WEB-036":              {},
	"WEB-037":              {},
	"WEB-038":              {},
	"WEB-039":              {},
	"WEB-040":              {},
	"WEB-041":              {},
	"WEB-042":              {},
	"WEB-043":              {},
	"WEB-044":              {},
	"SITE-SHELL-STALE-001": {},
	"TEMPLATE-SHELL-001":   {},
	"TEMPLATE-SHELL-002":   {},
	"TEMPLATE-SHELL-003":   {},
	"TEMPLATE-SHELL-004":   {},
	"TEMPLATE-SHELL-005":   {},
}

type websiteScenarioLedger struct {
	Scenarios []websiteScenario `json:"scenarios"`
}

type websiteScenario struct {
	ID              string `json:"id"`
	TestFile        string `json:"test_file"`
	TestSymbol      string `json:"test_symbol"`
	CoverageStatus  string `json:"coverage_status"`
	ExecutionStatus string `json:"execution_status"`
}

func TestWebsiteScenarioLedgerAcceptsUnmappedBlockedScenarios(t *testing.T) {
	root := websiteRepositoryRoot(t)
	websiteAssertLedgerTestReference(t, root, websiteScenario{
		ID:              "WEB-999",
		CoverageStatus:  "blocked",
		ExecutionStatus: "blocked",
	})

	invalid := []websiteScenario{
		{ID: "WEB-999", CoverageStatus: "blocked"},
		{ID: "WEB-999", TestFile: "tests/go/example_test.go", CoverageStatus: "blocked", ExecutionStatus: "blocked"},
		{ID: "WEB-999", TestSymbol: "TestExample/WEB-999", CoverageStatus: "blocked", ExecutionStatus: "blocked"},
		{ID: "WEB-999", CoverageStatus: "blocked", ExecutionStatus: "pass"},
	}
	for index, scenario := range invalid {
		if err := websiteLedgerTestReferenceError(root, scenario); err == nil {
			t.Errorf("invalid unmapped scenario %d was accepted: %+v", index, scenario)
		}
	}
}

func TestWebsiteScenarioLedger(t *testing.T) {
	root := websiteRepositoryRoot(t)
	ledgerPath := filepath.Join(root, "tests", "qa", "website-scenarios.json")
	contents, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatalf("read Website scenario ledger: %v", err)
	}

	var ledger websiteScenarioLedger
	if err := json.Unmarshal(contents, &ledger); err != nil {
		t.Fatalf("decode Website scenario ledger: %v", err)
	}
	if len(ledger.Scenarios) == 0 {
		t.Fatal("Website scenario ledger is empty")
	}

	scenariosByID := make(map[string]websiteScenario, len(ledger.Scenarios))
	for _, scenario := range ledger.Scenarios {
		if scenario.ID == "" {
			t.Fatal("Website scenario ledger contains an empty ID")
		}
		if _, exists := scenariosByID[scenario.ID]; exists {
			t.Fatalf("Website scenario ledger duplicates %s", scenario.ID)
		}
		scenariosByID[scenario.ID] = scenario
	}

	ledgerIDs := sortedWebsiteScenarioIDs(scenariosByID)
	registeredIDs := sortedWebsiteScenarioSet(websiteScenarioIDs)
	if strings.Join(ledgerIDs, ",") != strings.Join(registeredIDs, ",") {
		t.Fatalf("ledger IDs = %v, registered acceptance IDs = %v", ledgerIDs, registeredIDs)
	}

	for _, scenarioID := range ledgerIDs {
		scenario := scenariosByID[scenarioID]
		t.Run(scenarioID, func(t *testing.T) {
			websiteAssertLedgerTestReference(t, root, scenario)
		})
	}
}

func TestWebsiteScenarioLedgerReferenceRequiresExactSubtest(t *testing.T) {
	source := []byte(`
package application_test

func TestExpected(t *testing.T) {
	t.Run("OTHER-001", func(t *testing.T) {})
}

func TestOther(t *testing.T) {
	t.Run("WEB-001", func(t *testing.T) {})
}

func TestFakeReceiver(t *testing.T) {
	fake.Run("WEB-002", func(t *testing.T) {})
}

func TestShadowedParameter(t *testing.T) {
	{
		t := fake
		t.Run("WEB-003", func(t *testing.T) {})
	}
}

func TestNested(t *testing.T) {
	t.Run("PARENT", func(t *testing.T) {
		t.Run("WEB-004", func(t *testing.T) {})
	})
}
`)
	if websiteSourceContainsSubtest(source, "TestExpected", "WEB-001") {
		t.Fatal("accepted a subtest ID declared by another test function")
	}
	if !websiteSourceContainsSubtest(source, "TestOther", "WEB-001") {
		t.Fatal("did not recognize a subtest declared by its test function")
	}
	if websiteSourceContainsSubtest(source, "TestFakeReceiver", "WEB-002") {
		t.Fatal("accepted a subtest declared by a fake receiver")
	}
	if websiteSourceContainsSubtest(source, "TestShadowedParameter", "WEB-003") {
		t.Fatal("accepted a subtest declared by a shadowed parameter")
	}
	if !websiteSourceContainsSubtestPath(source, "TestNested", []string{"PARENT", "WEB-004"}) {
		t.Fatal("did not recognize the exact nested subtest path")
	}
	if websiteSourceContainsSubtestPath(source, "TestNested", []string{"OTHER", "WEB-004"}) {
		t.Fatal("accepted the nested scenario under a different parent")
	}
}

func TestWebsiteScenarioLedgerAcceptsExactScriptReference(t *testing.T) {
	root := t.TempDir()
	qaDir := filepath.Join(root, "tests", "qa")
	if err := os.MkdirAll(qaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scenario := websiteScenario{
		ID:              "WEB-038",
		TestFile:        "tests/qa/recovery.sh",
		TestSymbol:      "Script/WEB-038",
		CoverageStatus:  "covered",
		ExecutionStatus: "pass",
	}

	valid := "#!/usr/bin/env bash\n# acceptance-scenario: WEB-038\nprintf 'WEB-038 PASS: recovered\\n'\n"
	if err := os.WriteFile(filepath.Join(qaDir, "recovery.sh"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := websiteLedgerTestReferenceError(root, scenario); err != nil {
		t.Fatalf("valid script reference was rejected: %v", err)
	}

	for name, source := range map[string]string{
		"wrong scenario marker": "#!/usr/bin/env bash\n# acceptance-scenario: WEB-039\nprintf 'WEB-038 PASS: recovered\\n'\n",
		"missing result marker": "#!/usr/bin/env bash\n# acceptance-scenario: WEB-038\nprintf 'recovered\\n'\n",
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(qaDir, "recovery.sh"), []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := websiteLedgerTestReferenceError(root, scenario); err == nil {
				t.Fatal("invalid script reference was accepted")
			}
		})
	}

	wrongExtension := scenario
	wrongExtension.TestFile = "tests/qa/recovery.txt"
	if err := os.WriteFile(filepath.Join(qaDir, "recovery.txt"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := websiteLedgerTestReferenceError(root, wrongExtension); err == nil {
		t.Fatal("non-shell script reference was accepted")
	}
}

func websiteAssertLedgerTestReference(t *testing.T, root string, scenario websiteScenario) {
	t.Helper()
	if err := websiteLedgerTestReferenceError(root, scenario); err != nil {
		t.Fatal(err)
	}
}

func websiteLedgerTestReferenceError(root string, scenario websiteScenario) error {
	if scenario.TestFile == "" && scenario.TestSymbol == "" &&
		scenario.CoverageStatus == "blocked" && scenario.ExecutionStatus == "blocked" {
		return nil
	}
	if scenario.TestFile == "" || filepath.IsAbs(scenario.TestFile) || strings.Contains(scenario.TestFile, "..") {
		return fmt.Errorf("%s has invalid test_file %q", scenario.ID, scenario.TestFile)
	}
	symbolPath := strings.Split(scenario.TestSymbol, "/")
	if len(symbolPath) < 2 || symbolPath[0] == "" || symbolPath[len(symbolPath)-1] != scenario.ID {
		return fmt.Errorf("%s has invalid test_symbol %q", scenario.ID, scenario.TestSymbol)
	}
	functionName := symbolPath[0]

	testPath := filepath.Join(root, filepath.FromSlash(scenario.TestFile))
	source, err := os.ReadFile(testPath)
	if err != nil {
		return fmt.Errorf("%s read %s: %w", scenario.ID, scenario.TestFile, err)
	}
	if scenario.TestSymbol == "Script/"+scenario.ID {
		if filepath.Ext(scenario.TestFile) != ".sh" {
			return fmt.Errorf("%s script test file %s must have a .sh extension", scenario.ID, scenario.TestFile)
		}
		contents := string(source)
		marker := regexp.MustCompile(`(?m)^# acceptance-scenario: ` + regexp.QuoteMeta(scenario.ID) + `$`)
		if !marker.Match(source) {
			return fmt.Errorf("%s script %s does not declare its exact acceptance marker", scenario.ID, scenario.TestFile)
		}
		if !strings.Contains(contents, scenario.ID+" PASS:") {
			return fmt.Errorf("%s script %s does not declare its PASS result marker", scenario.ID, scenario.TestFile)
		}
		return nil
	}
	functionPattern := regexp.MustCompile(`(?m)^func\s+` + regexp.QuoteMeta(functionName) + `\s*\(`)
	if !functionPattern.Match(source) {
		return fmt.Errorf("%s test file %s does not declare %s", scenario.ID, scenario.TestFile, functionName)
	}
	if !strings.Contains(string(source), `"`+scenario.ID+`"`) {
		return fmt.Errorf("%s test file %s does not declare its subtest ID", scenario.ID, scenario.TestFile)
	}
	if scenario.CoverageStatus == "covered" && !websiteSourceContainsSubtestPath(source, functionName, symbolPath[1:]) {
		return fmt.Errorf("%s covered test symbol %s does not declare its exact subtest", scenario.ID, scenario.TestSymbol)
	}
	return nil
}

func websiteSourceContainsSubtest(source []byte, functionName, subtestID string) bool {
	return websiteSourceContainsSubtestPath(source, functionName, []string{subtestID})
}

func websiteSourceContainsSubtestPath(source []byte, functionName string, subtestPath []string) bool {
	if len(subtestPath) == 0 {
		return false
	}
	file, err := parser.ParseFile(token.NewFileSet(), "ledger_reference.go", source, 0)
	if err != nil {
		return false
	}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Name.Name != functionName || function.Body == nil {
			continue
		}
		testingParameters := websiteTestingTParameters(function)
		if len(testingParameters) == 0 {
			return false
		}
		return websiteASTContainsSubtestPath(function.Body, testingParameters, subtestPath)
	}
	return false
}

func websiteASTContainsSubtestPath(node ast.Node, testingParameters map[*ast.Object]struct{}, subtestPath []string) bool {
	if node == nil || len(subtestPath) == 0 {
		return false
	}
	found := false
	ast.Inspect(node, func(node ast.Node) bool {
		if found {
			return false
		}
		if _, ok := node.(*ast.FuncLit); ok {
			return false
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Run" || len(call.Args) == 0 {
			return true
		}
		receiver, ok := selector.X.(*ast.Ident)
		if !ok {
			return true
		}
		if _, ok := testingParameters[receiver.Obj]; !ok {
			return true
		}
		label, ok := call.Args[0].(*ast.BasicLit)
		if !ok || label.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(label.Value)
		if err != nil || value != subtestPath[0] {
			return true
		}
		if len(subtestPath) == 1 {
			found = true
			return false
		}
		if len(call.Args) < 2 {
			return true
		}
		callback, ok := call.Args[1].(*ast.FuncLit)
		if !ok {
			return true
		}
		callbackParameters := websiteTestingTParameterList(callback.Type.Params)
		if len(callbackParameters) > 0 && websiteASTContainsSubtestPath(callback.Body, callbackParameters, subtestPath[1:]) {
			found = true
			return false
		}
		return true
	})
	return found
}

func websiteTestingTParameters(function *ast.FuncDecl) map[*ast.Object]struct{} {
	if function == nil {
		return nil
	}
	return websiteTestingTParameterList(function.Type.Params)
}

func websiteTestingTParameterList(fields *ast.FieldList) map[*ast.Object]struct{} {
	parameters := make(map[*ast.Object]struct{})
	if fields == nil {
		return parameters
	}
	for _, parameter := range fields.List {
		pointer, ok := parameter.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		selector, ok := pointer.X.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "T" {
			continue
		}
		packageName, ok := selector.X.(*ast.Ident)
		if !ok || packageName.Name != "testing" {
			continue
		}
		for _, name := range parameter.Names {
			if name.Obj != nil {
				parameters[name.Obj] = struct{}{}
			}
		}
	}
	return parameters
}

func websiteRepositoryRoot(t *testing.T) string {
	t.Helper()
	current, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	for {
		if info, statErr := os.Stat(filepath.Join(current, "go.work")); statErr == nil && !info.IsDir() {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			t.Fatal("could not find repository go.work")
		}
		current = parent
	}
}

func sortedWebsiteScenarioIDs(scenarios map[string]websiteScenario) []string {
	ids := make([]string, 0, len(scenarios))
	for id := range scenarios {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedWebsiteScenarioSet(scenarios map[string]struct{}) []string {
	ids := make([]string, 0, len(scenarios))
	for id := range scenarios {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
