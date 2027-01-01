package featuretree

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var ErrCapabilities = errors.New("invalid feature composition capabilities")

var compositionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
var exportName = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
var apiVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func ValidateCapabilities(c *Capabilities) error {
	if c == nil || c.Modes == nil || c.Slots == nil || c.Exports == nil ||
		len(c.Slots) > 32 || len(c.Exports) > 128 ||
		(!c.UI && (c.Document || len(c.Modes) != 0 || len(c.Slots) != 0)) ||
		(c.UI && len(c.Modes) == 0) || (!c.UI && len(c.Exports) == 0) ||
		(len(c.Exports) == 0 && c.LibraryAPI != "") ||
		(len(c.Exports) > 0 && (!apiVersion.MatchString(c.LibraryAPI) || strings.TrimSpace(c.LibraryAPI) != c.LibraryAPI)) ||
		len(c.Dependencies) > 64 {
		return fmt.Errorf("%w: composition capabilities", ErrCapabilities)
	}
	modes := map[RenderMode]bool{}
	for _, mode := range c.Modes {
		if (mode != Prerender && mode != Client) || modes[mode] {
			return fmt.Errorf("%w: composition mode", ErrCapabilities)
		}
		modes[mode] = true
	}
	if c.Document && !modes[Prerender] {
		return fmt.Errorf("%w: document requires prerender", ErrCapabilities)
	}
	slots := map[string]bool{}
	for _, slot := range c.Slots {
		if !compositionID.MatchString(slot.ID) || slots[slot.ID] || slot.Min < 0 ||
			slot.Max < slot.Min || slot.Max > 10000 || len(slot.Accepts) == 0 || len(slot.Accepts) > 256 {
			return fmt.Errorf("%w: composition slot", ErrCapabilities)
		}
		slots[slot.ID] = true
		keys := map[string]bool{}
		for _, key := range slot.Accepts {
			if !compositionID.MatchString(key) || keys[key] {
				return fmt.Errorf("%w: composition slot feature", ErrCapabilities)
			}
			keys[key] = true
		}
	}
	exports := map[string]bool{}
	for _, name := range c.Exports {
		if !exportName.MatchString(name) || exports[name] {
			return fmt.Errorf("%w: composition export", ErrCapabilities)
		}
		exports[name] = true
	}
	dependencies := map[string]bool{}
	for _, dependency := range c.Dependencies {
		if !compositionID.MatchString(dependency.Key) || dependencies[dependency.Key] ||
			dependency.Range == "" || len(dependency.Range) > 128 ||
			strings.TrimSpace(dependency.Range) != dependency.Range || !apiVersion.MatchString(dependency.APIVersion) {
			return fmt.Errorf("%w: dependency", ErrCapabilities)
		}
		dependencies[dependency.Key] = true
	}
	return nil
}
