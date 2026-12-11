// Package tagpolicy selects newer image tags using semantic version policies.
package tagpolicy

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"kit.getarcane.app/semver"
	"kit.getarcane.app/updater/refs"
	"kit.getarcane.app/updater/types"
)

type (
	// Candidate is an eligible newer tag and its parsed semantic version string.
	Candidate struct {
		Tag     string
		Version string
	}

	compiledPolicy struct {
		pattern       *regexp.Regexp
		constraint    *semver.Constraints
		versionSubexp int
		// partial accepts major or major.minor versions; candidates must then match the current tag's precision.
		partial bool
	}

	rankedCandidate struct {
		tag     string
		version semver.Version
	}
)

// Resolve validates policy and picks its strategy: digest unless a constraint or tag pattern is set,
// while auto follows stable complete semantic versions and uses digests for other tags. Strategy tag,
// a constraint or a tag pattern also accept partial versions such as 18.6.
func Resolve(imageRef string, policy types.Policy) (types.Policy, error) {
	strategy := strings.TrimSpace(policy.Strategy)
	if refs.IsImmutableReference(imageRef) || strategy == "digest" {
		return types.Policy{
			Strategy:   "digest",
			Constraint: policy.Constraint,
			TagPattern: policy.TagPattern,
		}, nil
	}
	switch strategy {
	case "", "auto", "tag":
	default:
		return policy, fmt.Errorf("unknown update strategy %q", policy.Strategy)
	}
	parsed, err := refs.NormalizeReference(imageRef)
	if err != nil {
		return policy, err
	}
	version, parseErr := (compiledPolicy{versionSubexp: -1}).parse(parsed.Tag)
	if policy.Constraint == "" && policy.TagPattern == "" && (strategy == "" || (strategy == "auto" && (parseErr != nil || version.Prerelease() != ""))) {
		return types.Policy{
			Strategy:   "digest",
			Constraint: policy.Constraint,
			TagPattern: policy.TagPattern,
		}, nil //nolint:nilerr // Non-version tags intentionally select digest updates in auto mode.
	}
	_, _, err = compileAndParseCurrent(parsed.Tag, policy)
	return types.Policy{
		Strategy:   "tag",
		Constraint: policy.Constraint,
		TagPattern: policy.TagPattern,
	}, err
}

// Candidates returns current's parsed semantic version and all eligible newer tags in descending
// preference order (highest version first, then lexically smallest tag), deduplicated by tag name.
func Candidates(current string, tags []string, policy types.Policy) (string, []Candidate, error) {
	compiled, currentVersion, err := compileAndParseCurrent(current, policy)
	if err != nil {
		return "", nil, err
	}
	ranked := make([]rankedCandidate, 0, len(tags))
	for _, tag := range tags {
		version, ok := compiled.eligible(tag, currentVersion)
		if !ok {
			continue
		}
		ranked = append(ranked, rankedCandidate{version: version, tag: tag})
	}
	slices.SortFunc(ranked, func(a, b rankedCandidate) int {
		if c := b.version.Compare(a.version); c != 0 {
			return c
		}
		return cmp.Compare(a.tag, b.tag)
	})
	ranked = slices.CompactFunc(ranked, func(a, b rankedCandidate) bool {
		return a.tag == b.tag
	})
	candidates := make([]Candidate, len(ranked))
	for i, item := range ranked {
		candidates[i] = Candidate{Tag: item.tag, Version: display(item.version)}
	}
	return display(currentVersion), candidates, nil
}

// Select returns the highest eligible newer tag, or current when none qualifies.
// Equal candidate versions are resolved using the lexically smallest tag.
func Select(current string, tags []string, policy types.Policy) (string, error) {
	compiled, currentVersion, err := compileAndParseCurrent(current, policy)
	if err != nil {
		return "", err
	}
	selected := current
	best := currentVersion
	for _, tag := range tags {
		version, ok := compiled.eligible(tag, currentVersion)
		if !ok {
			continue
		}
		if version.GreaterThan(best) || (version.Equal(best) && tag < selected) {
			selected, best = tag, version
		}
	}
	return selected, nil
}

// Version extracts and parses a tag's semantic version.
func Version(tag string, policy types.Policy) (string, error) {
	compiled, err := compile(policy)
	if err != nil {
		return "", err
	}
	version, err := compiled.parse(tag)
	if err != nil {
		return "", err
	}
	return display(version), nil
}

func compileAndParseCurrent(current string, policy types.Policy) (compiledPolicy, semver.Version, error) {
	compiled, err := compile(policy)
	if err != nil {
		return compiledPolicy{}, semver.Version{}, err
	}
	currentVersion, err := compiled.parse(current)
	if err != nil {
		return compiledPolicy{}, semver.Version{}, fmt.Errorf("invalid current tag %q: %w", current, err)
	}
	if compiled.pattern == nil && currentVersion.Prerelease() != "" && (compiled.constraint == nil || !compiled.constraint.Check(currentVersion)) {
		return compiledPolicy{}, semver.Version{}, fmt.Errorf("current tag %q needs a tag pattern or an explicit constraint admitting its prerelease", current)
	}
	return compiled, currentVersion, nil
}

func compile(policy types.Policy) (compiledPolicy, error) {
	compiled := compiledPolicy{
		versionSubexp: -1,
		partial:       strings.TrimSpace(policy.Strategy) == "tag" || policy.Constraint != "" || policy.TagPattern != "",
	}
	if policy.TagPattern != "" {
		pattern, err := regexp.Compile(`\A(?:` + policy.TagPattern + `)\z`)
		if err != nil {
			return compiledPolicy{}, fmt.Errorf("invalid tag pattern: %w", err)
		}
		count := 0
		for _, name := range pattern.SubexpNames() {
			if name == "version" {
				count++
			}
		}
		if count > 1 {
			return compiledPolicy{}, errors.New("tag pattern must have at most one named version capture")
		}
		compiled.pattern = pattern
		compiled.versionSubexp = pattern.SubexpIndex("version")
	}
	if policy.Constraint != "" {
		constraint, err := semver.NewConstraint(policy.Constraint)
		if err != nil {
			return compiledPolicy{}, fmt.Errorf("invalid tag constraint: %w", err)
		}
		compiled.constraint = constraint
	}
	return compiled, nil
}

func (c compiledPolicy) eligible(tag string, current semver.Version) (semver.Version, bool) {
	version, err := c.parse(tag)
	if err != nil || !version.GreaterThan(current) {
		return semver.Version{}, false
	}
	if c.partial && precision(version) != precision(current) {
		return semver.Version{}, false
	}
	if c.constraint != nil {
		return version, c.constraint.Check(version)
	}
	if version.Prerelease() != "" || version.Major() != current.Major() || (current.Major() == 0 && version.Minor() != current.Minor()) {
		return semver.Version{}, false
	}
	return version, true
}

func (c compiledPolicy) parse(tag string) (semver.Version, error) {
	value := tag
	if c.pattern != nil {
		matches := c.pattern.FindStringSubmatch(tag)
		if matches == nil {
			return semver.Version{}, errors.New("tag does not match tag pattern")
		}
		if c.versionSubexp >= 0 {
			value = matches[c.versionSubexp]
		}
	}
	if c.partial {
		version, err := semver.Parse(value)
		if err != nil {
			return semver.Version{}, fmt.Errorf("tag must contain a semantic version: %w", err)
		}
		return version, nil
	}
	version, err := semver.ParseStrict(value)
	if err != nil {
		return semver.Version{}, fmt.Errorf("tag must contain a complete semantic version: %w", err)
	}
	return version, nil
}

// precision counts the version components written in the tag, so 18.6 is 2 and 18.6.1 is 3.
func precision(version semver.Version) int {
	core, _, _ := strings.Cut(strings.TrimPrefix(version.Original(), "v"), "-")
	core, _, _ = strings.Cut(core, "+")
	return strings.Count(core, ".") + 1
}

// display formats a version with the precision written in its tag, so 18.6 stays 18.6.
func display(version semver.Version) string {
	if p := precision(version); p < 3 {
		return strings.Join(strings.SplitN(version.String(), ".", 3)[:p], ".")
	}
	return version.String()
}
