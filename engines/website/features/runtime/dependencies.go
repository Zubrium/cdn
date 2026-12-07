package runtime

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

var (
	ErrDependency = errors.New("invalid feature dependency graph")
	ErrCycle      = errors.New("feature dependency cycle")
	ErrLock       = errors.New("feature dependency lock mismatch")
)

const MaxDependencyLockEntries = 128

// Dependency is one manifest-declared provider requirement. The range is a
// bounded SemVer expression; clients cannot pin a package digest directly.
type Dependency struct {
	FeatureID  string   `json:"featureKey"`
	Range      string   `json:"range"`
	APIVersion string   `json:"apiVersion"`
	Exports    []string `json:"exports"`
}

// Candidate is one catalog entry. Digest and public API version are immutable.
type Candidate struct {
	FeatureID  string
	Version    string
	Digest     string
	APIVersion string
	Kind       string
	Exports    []string
	Depends    []Dependency
}

// LockEntry fixes the exact provider used by a ready snapshot.
type LockEntry struct {
	FeatureID  string `json:"featureId"`
	Version    string `json:"version"`
	Digest     string `json:"digest"`
	APIVersion string `json:"apiVersion"`
}

// Resolver resolves manifest dependency ranges against a catalog and an
// existing immutable lock. Resolution is deterministic and cycle-free.
type Resolver struct {
	catalog map[string][]Candidate
}

func NewResolver(catalog []Candidate) (*Resolver, error) {
	index := make(map[string][]Candidate, len(catalog))
	for _, candidate := range catalog {
		if candidate.FeatureID == "" || !semverPattern.MatchString(candidate.Version) ||
			candidate.Digest == "" || !semverPattern.MatchString(candidate.APIVersion) ||
			candidate.Kind != ManifestKindProvider || len(candidate.Exports) == 0 {
			return nil, fmt.Errorf("%w: catalog candidate", ErrDependency)
		}
		if !uniqueExports(candidate.Exports) {
			return nil, fmt.Errorf("%w: provider exports", ErrDependency)
		}
		for _, dependency := range candidate.Depends {
			if dependency.FeatureID == "" || dependency.FeatureID == candidate.FeatureID ||
				!semverPattern.MatchString(dependency.APIVersion) || len(dependency.Exports) == 0 {
				return nil, fmt.Errorf("%w: provider dependency", ErrDependency)
			}
			if _, err := parseSemverRange(dependency.Range); err != nil || !uniqueExports(dependency.Exports) {
				return nil, fmt.Errorf("%w: provider dependency", ErrDependency)
			}
		}
		index[candidate.FeatureID] = append(index[candidate.FeatureID], candidate)
	}
	for featureID, candidates := range index {
		seenDigests := make(map[string]string, len(candidates))
		seenVersions := make(map[string]struct{}, len(candidates))
		for _, candidate := range candidates {
			if previous, exists := seenDigests[candidate.Digest]; exists && previous != candidate.Version {
				return nil, fmt.Errorf("%w: digest reused by %s", ErrDependency, featureID)
			}
			if _, exists := seenVersions[candidate.Version]; exists {
				return nil, fmt.Errorf("%w: ambiguous version %s@%s", ErrDependency, featureID, candidate.Version)
			}
			seenDigests[candidate.Digest] = candidate.Version
			seenVersions[candidate.Version] = struct{}{}
		}
	}
	return &Resolver{catalog: index}, nil
}

// Resolve returns a stable lock entries slice. When a previous lock entry still
// satisfies all current constraints it is preserved; otherwise the highest
// compatible catalog version is selected.
func (r *Resolver) Resolve(requirements []Dependency, previous []LockEntry) ([]LockEntry, error) {
	state := resolverState{constraints: map[string][]semverRange{}, requirements: map[string][]Dependency{}, selected: map[string]Candidate{}}
	for _, requirement := range requirements {
		if err := state.addRequirement(requirement); err != nil {
			return nil, err
		}
	}
	locked := make(map[string]LockEntry, len(previous))
	for _, entry := range previous {
		if entry.FeatureID == "" || !semverPattern.MatchString(entry.Version) || entry.Digest == "" || entry.APIVersion == "" {
			return nil, fmt.Errorf("%w: lock entry", ErrLock)
		}
		if _, exists := locked[entry.FeatureID]; exists {
			return nil, fmt.Errorf("%w: duplicate lock entry", ErrLock)
		}
		available := r.catalog[entry.FeatureID]
		stillPinned := false
		for _, candidate := range available {
			if candidate.Version == entry.Version && candidate.Digest == entry.Digest && candidate.APIVersion == entry.APIVersion {
				stillPinned = true
				break
			}
		}
		if !stillPinned {
			return nil, fmt.Errorf("%w: imported dependency %s changed after lock", ErrLock, entry.FeatureID)
		}
		locked[entry.FeatureID] = entry
	}

	resolved, err := r.solve(state, locked)
	if err != nil {
		return nil, err
	}
	if cycle := dependencyCycle(resolved); cycle != "" {
		return nil, fmt.Errorf("%w: %s", ErrCycle, cycle)
	}
	if len(resolved) > MaxDependencyLockEntries {
		return nil, fmt.Errorf("%w: dependency lock exceeds %d providers", ErrDependency, MaxDependencyLockEntries)
	}
	entries := make([]LockEntry, 0, len(resolved))
	for featureID, candidate := range resolved {
		entry := LockEntry{FeatureID: featureID, Version: candidate.Version, Digest: candidate.Digest, APIVersion: candidate.APIVersion}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].FeatureID < entries[j].FeatureID })
	return entries, nil
}

type resolverState struct {
	constraints  map[string][]semverRange
	requirements map[string][]Dependency
	selected     map[string]Candidate
}

func (state resolverState) clone() resolverState {
	copy := resolverState{constraints: make(map[string][]semverRange, len(state.constraints)),
		requirements: make(map[string][]Dependency, len(state.requirements)), selected: make(map[string]Candidate, len(state.selected))}
	for key, value := range state.constraints {
		copy.constraints[key] = append([]semverRange(nil), value...)
	}
	for key, value := range state.requirements {
		copy.requirements[key] = append([]Dependency(nil), value...)
	}
	for key, value := range state.selected {
		copy.selected[key] = value
	}
	return copy
}

func (state *resolverState) addRequirement(requirement Dependency) error {
	if requirement.FeatureID == "" || !providerKeyPattern.MatchString(requirement.FeatureID) ||
		!semverPattern.MatchString(requirement.APIVersion) || len(requirement.Exports) == 0 || !uniqueExports(requirement.Exports) {
		return fmt.Errorf("%w: provider requirement", ErrDependency)
	}
	parsed, err := parseSemverRange(requirement.Range)
	if err != nil {
		return err
	}
	requirement.Exports = append([]string(nil), requirement.Exports...)
	state.constraints[requirement.FeatureID] = append(state.constraints[requirement.FeatureID], parsed)
	state.requirements[requirement.FeatureID] = append(state.requirements[requirement.FeatureID], requirement)
	return nil
}

func (r *Resolver) solve(state resolverState, locked map[string]LockEntry) (map[string]Candidate, error) {
	ids := make([]string, 0, len(state.constraints))
	for id := range state.constraints {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if current, ok := state.selected[id]; ok && !satisfiesRequirements(current, state.constraints[id], state.requirements[id]) {
			return nil, fmt.Errorf("%w: incompatible requirements for %s", ErrDependency, id)
		}
	}
	var unresolved string
	for _, id := range ids {
		if _, ok := state.selected[id]; !ok {
			unresolved = id
			break
		}
	}
	if unresolved == "" {
		return state.selected, nil
	}
	candidates := append([]Candidate(nil), r.catalog[unresolved]...)
	if len(candidates) == 0 {
		return nil, fmt.Errorf("%w: unknown provider %s", ErrDependency, unresolved)
	}
	sort.Slice(candidates, func(i, j int) bool { return compareVersion(candidates[i].Version, candidates[j].Version) > 0 })
	lockedEntry := locked[unresolved]
	if lockedEntry.Version != "" {
		for index, candidate := range candidates {
			if candidate.Version == lockedEntry.Version && candidate.Digest == lockedEntry.Digest && candidate.APIVersion == lockedEntry.APIVersion {
				candidates = append([]Candidate{candidate}, append(candidates[:index], candidates[index+1:]...)...)
				break
			}
		}
	}
	var lastErr error
	for _, candidate := range candidates {
		lastErr = nil
		if !satisfiesRequirements(candidate, state.constraints[unresolved], state.requirements[unresolved]) {
			continue
		}
		branch := state.clone()
		branch.selected[unresolved] = candidate
		for _, dependency := range candidate.Depends {
			if err := branch.addRequirement(dependency); err != nil {
				lastErr = err
				break
			}
		}
		if lastErr != nil {
			continue
		}
		resolved, err := r.solve(branch, locked)
		if err == nil {
			return resolved, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("%w: no compatible provider version for %s", ErrDependency, unresolved)
}

func satisfiesRequirements(candidate Candidate, ranges []semverRange, requirements []Dependency) bool {
	version, err := parseVersion(candidate.Version)
	if err != nil || strings.Contains(strings.SplitN(candidate.Version, "+", 2)[0], "-") ||
		candidate.Kind != ManifestKindProvider || len(requirements) == 0 {
		return false
	}
	for _, constraint := range ranges {
		if !constraint.allows(version) {
			return false
		}
	}
	available := make(map[string]struct{}, len(candidate.Exports))
	for _, name := range candidate.Exports {
		available[name] = struct{}{}
	}
	for _, requirement := range requirements {
		if candidate.APIVersion != requirement.APIVersion {
			return false
		}
		for _, name := range requirement.Exports {
			if _, ok := available[name]; !ok {
				return false
			}
		}
	}
	return true
}

func dependencyCycle(selected map[string]Candidate) string {
	state := make(map[string]uint8, len(selected))
	var visit func(string) string
	visit = func(id string) string {
		if state[id] == 1 {
			return id
		}
		if state[id] == 2 {
			return ""
		}
		state[id] = 1
		for _, dependency := range selected[id].Depends {
			if _, included := selected[dependency.FeatureID]; !included {
				continue
			}
			if cycle := visit(dependency.FeatureID); cycle != "" {
				return cycle
			}
		}
		state[id] = 2
		return ""
	}
	ids := make([]string, 0, len(selected))
	for id := range selected {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if cycle := visit(id); cycle != "" {
			return cycle
		}
	}
	return ""
}

func uniqueExports(names []string) bool {
	if len(names) == 0 {
		return false
	}
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if !exportNamePattern.MatchString(name) {
			return false
		}
		if _, exists := seen[name]; exists {
			return false
		}
		seen[name] = struct{}{}
	}
	return true
}

type semverRange struct {
	min    [3]int
	max    [3]int
	hasMin bool
	hasMax bool
	maxInc bool
}

func (value semverRange) allows(version [3]int) bool {
	if value.hasMin && compareParts(version, value.min) < 0 {
		return false
	}
	if value.hasMax {
		cmp := compareParts(version, value.max)
		if cmp > 0 || (cmp == 0 && !value.maxInc) {
			return false
		}
	}
	return true
}

func parseSemverRange(expression string) (semverRange, error) {
	value := strings.TrimSpace(expression)
	if value == "" {
		return semverRange{}, fmt.Errorf("%w: empty range", ErrDependency)
	}
	parse := func(text string) ([3]int, error) {
		if !stableVersionPattern.MatchString(text) {
			return [3]int{}, fmt.Errorf("%w: stable semver range required", ErrDependency)
		}
		parts := strings.Split(text, ".")
		if len(parts) != 3 {
			return [3]int{}, fmt.Errorf("%w: version", ErrDependency)
		}
		var result [3]int
		for i, part := range parts {
			number, err := strconv.Atoi(part)
			if err != nil || number < 0 || (i > 0 && part != strconv.Itoa(number)) {
				return [3]int{}, fmt.Errorf("%w: version", ErrDependency)
			}
			result[i] = number
		}
		return result, nil
	}
	switch {
	case strings.HasPrefix(value, "^"):
		min, err := parse(strings.TrimPrefix(value, "^"))
		if err != nil {
			return semverRange{}, fmt.Errorf("%w: caret range", ErrDependency)
		}
		max := min
		if min[0] > 0 {
			max = [3]int{min[0] + 1, 0, 0}
		} else if min[1] > 0 {
			max = [3]int{0, min[1] + 1, 0}
		} else {
			max = [3]int{0, 0, min[2] + 1}
		}
		return semverRange{min: min, max: max, hasMin: true, hasMax: true}, nil
	case strings.HasPrefix(value, "~"):
		min, err := parse(strings.TrimPrefix(value, "~"))
		if err != nil {
			return semverRange{}, err
		}
		return semverRange{min: min, max: [3]int{min[0], min[1] + 1, 0}, hasMin: true, hasMax: true}, nil
	case strings.HasPrefix(value, ">="):
		min, err := parse(strings.TrimPrefix(value, ">="))
		return semverRange{min: min, hasMin: true}, err
	case strings.HasPrefix(value, "<"):
		max, err := parse(strings.TrimPrefix(value, "<"))
		return semverRange{max: max, hasMax: true}, err
	default:
		min, err := parse(value)
		return semverRange{min: min, max: min, hasMin: true, hasMax: true, maxInc: true}, err
	}
}

func parseVersion(value string) ([3]int, error) {
	base := strings.SplitN(value, "-", 2)[0]
	base = strings.SplitN(base, "+", 2)[0]
	parts := strings.Split(base, ".")
	if len(parts) != 3 {
		return [3]int{}, fmt.Errorf("%w: version", ErrDependency)
	}
	var result [3]int
	for i, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil || number < 0 {
			return [3]int{}, fmt.Errorf("%w: version", ErrDependency)
		}
		result[i] = number
	}
	return result, nil
}

func compareVersion(left, right string) int {
	a, _ := parseVersion(left)
	b, _ := parseVersion(right)
	return compareParts(a, b)
}

func compareParts(left, right [3]int) int {
	for i := range left {
		if left[i] < right[i] {
			return -1
		}
		if left[i] > right[i] {
			return 1
		}
	}
	return 0
}
