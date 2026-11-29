package profile

import (
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

// DriftType represents the type of configuration drift
type DriftType string

const (
	DriftMissing    DriftType = "missing"     // In manifest but not in directory
	DriftExtra      DriftType = "extra"       // In directory but not in manifest
	DriftBroken     DriftType = "broken"      // Symlink exists but is broken
	DriftMismatched DriftType = "mismatched"  // Symlink points to wrong target
	DriftHubMissing DriftType = "hub_missing" // In manifest but hub item doesn't exist
)

// DriftItem represents a single drift issue
type DriftItem struct {
	Type       DriftType
	ItemType   config.HubItemType
	ItemName   string
	Expected   string // Expected target (for mismatched)
	Actual     string // Actual target (for mismatched)
	BundleName string // Parent bundle name (for bundle member drift)
	MemberType string // Member type within bundle (e.g. "skills")
	MemberName string // Member name within bundle
}

// DriftReport contains all drift issues for a profile
type DriftReport struct {
	Profile string
	Issues  []DriftItem
}

// HasDrift returns true if there are any issues
func (r *DriftReport) HasDrift() bool {
	return len(r.Issues) > 0
}

// IssuesByType groups issues by drift type
func (r *DriftReport) IssuesByType() map[DriftType][]DriftItem {
	result := make(map[DriftType][]DriftItem)
	for _, issue := range r.Issues {
		result[issue.Type] = append(result[issue.Type], issue)
	}
	return result
}

// FixOptions configures the fix behavior
type FixOptions struct {
	DryRun            bool
	Force             bool                                           // Auto-remove hub_missing items without confirmation
	ConfirmHubMissing func(items []DriftItem) ([]DriftItem, error) // Callback to confirm which hub_missing items to remove
}

// FixResult contains the result of a fix operation
type FixResult struct {
	Actions         []string
	ManifestUpdated bool
	RemovedItems    []DriftItem
}

// Detector detects configuration drift
type Detector struct {
	paths  *config.Paths
	symMgr *symlink.Manager
}

// NewDetector creates a new drift detector
func NewDetector(paths *config.Paths) *Detector {
	return &Detector{
		paths:  paths,
		symMgr: symlink.New(),
	}
}

// Detect checks a profile for configuration drift
func (d *Detector) Detect(profile *Profile) (*DriftReport, error) {
	report := &DriftReport{Profile: profile.Name}

	// Through a symlinked type directory, Fix would remove or replace the files
	// it points at — hub items themselves.
	if err := checkProfileItemDirs(profile.Path); err != nil {
		return nil, err
	}

	// Check each hub item type (except settings-templates which are referenced by name, not symlinked)
	for _, itemType := range config.AllHubItemTypes() {
		if itemType == config.HubSettingsTemplates {
			continue
		}
		issues, err := d.detectItemTypeDrift(profile, itemType)
		if err != nil {
			return nil, err
		}
		report.Issues = append(report.Issues, issues...)
	}

	// Bundles are composite: check their presence and that every member symlink
	// they materialize is still in place.
	bundleIssues, err := d.detectBundleDrift(profile)
	if err != nil {
		return nil, err
	}
	report.Issues = append(report.Issues, bundleIssues...)

	return report, nil
}

// detectItemTypeDrift checks drift for a specific item type
func (d *Detector) detectItemTypeDrift(profile *Profile, itemType config.HubItemType) ([]DriftItem, error) {
	var issues []DriftItem

	// manifestItems maps hub name -> link name (basename for rules)
	manifestItems := make(map[string]bool)
	manifestLinkNames := make(map[string]bool)
	for _, name := range profile.Manifest.GetHubItems(itemType) {
		manifestItems[name] = true
		linkName := name
		if itemType == config.HubRules {
			linkName = filepath.Base(name)
			if !ruleFileMatchesHarness(d.paths.HubItemPath(itemType, name), "claude") {
				continue
			}
		}
		manifestLinkNames[linkName] = true
	}

	// Member symlinks materialized by linked bundles live in this same leaf dir
	// but are tracked only by bundle name. Treat them as known so they are not
	// reported (and then destroyed by Fix) as "extra" items.
	for linkName := range d.bundleMemberLinkNames(profile, itemType) {
		manifestLinkNames[linkName] = true
	}

	itemDir := filepath.Join(profile.Path, string(itemType))

	// Check for missing items (in manifest but not in directory)
	for name := range manifestItems {
		linkName := name
		if itemType == config.HubRules {
			linkName = filepath.Base(name)
		}
		itemPath := filepath.Join(itemDir, linkName)
		hubPath := d.paths.HubItemPath(itemType, name)

		// Check if hub item exists first
		if _, err := os.Stat(hubPath); os.IsNotExist(err) {
			issues = append(issues, DriftItem{
				Type:     DriftHubMissing,
				ItemType: itemType,
				ItemName: name,
			})
			continue
		}
		if itemType == config.HubRules && !ruleFileMatchesHarness(hubPath, "claude") {
			continue
		}

		info, err := d.symMgr.Info(itemPath)
		if err != nil {
			return nil, err
		}

		if !info.Exists {
			issues = append(issues, DriftItem{
				Type:     DriftMissing,
				ItemType: itemType,
				ItemName: name,
			})
			continue
		}

		if info.IsSymlink {
			// Check if symlink is broken
			if info.IsBroken {
				issues = append(issues, DriftItem{
					Type:     DriftBroken,
					ItemType: itemType,
					ItemName: name,
					Actual:   info.Target,
				})
				continue
			}

			// Check if symlink points to correct target
			expectedTarget := d.paths.HubItemPath(itemType, name)
			valid, err := d.symMgr.Validate(itemPath, expectedTarget)
			if err != nil {
				return nil, err
			}
			if !valid {
				issues = append(issues, DriftItem{
					Type:     DriftMismatched,
					ItemType: itemType,
					ItemName: name,
					Expected: expectedTarget,
					Actual:   info.Target,
				})
			}
		}
	}

	// Check for extra items (in directory but not in manifest)
	entries, err := os.ReadDir(itemDir)
	if err != nil {
		if os.IsNotExist(err) {
			return issues, nil
		}
		return nil, err
	}

	for _, entry := range entries {
		name := entry.Name()
		if name[0] == '.' {
			continue
		}

		if !ccpMayRemove(d.paths, itemType, filepath.Join(itemDir, name)) {
			continue // the user's own style, never ccp's to remove
		}
		if !manifestLinkNames[name] {
			issues = append(issues, DriftItem{
				Type:     DriftExtra,
				ItemType: itemType,
				ItemName: name,
			})
		}
	}

	return issues, nil
}

// bundleMemberLinkNames returns the set of profile link names contributed by
// linked bundles for a given leaf item type, so bundle-materialized symlinks
// are not mistaken for un-tracked "extra" items.
func (d *Detector) bundleMemberLinkNames(profile *Profile, itemType config.HubItemType) map[string]bool {
	names := make(map[string]bool)
	for linkName, target := range BundleMemberLinks(d.paths, profile.Manifest, itemType) {
		if itemType == config.HubRules && !ruleFileMatchesHarness(target, "claude") {
			continue
		}
		names[linkName] = true
	}
	return names
}

// BundleMemberLinks maps each profile link name that linked bundles contribute
// for a leaf item type to the bundle member it points at.
func BundleMemberLinks(paths *config.Paths, manifest *Manifest, itemType config.HubItemType) map[string]string {
	links := make(map[string]string)
	for _, bundleName := range manifest.Hub.Bundles {
		bundle, err := hub.LoadBundle(paths.BundlesDir(), bundleName)
		if err != nil {
			continue
		}
		for _, member := range bundle.Members.AllComponents() {
			if member.Type != string(itemType) {
				continue
			}
			linkName := member.Name
			if itemType == config.HubRules {
				linkName = filepath.Base(member.Name)
			}
			links[linkName] = filepath.Join(paths.BundleDir(bundleName), member.Type, member.Name)
		}
	}
	return links
}

// detectBundleDrift checks each linked bundle: that it still exists in the hub
// and that every member symlink it should have materialized is present.
func (d *Detector) detectBundleDrift(profile *Profile) ([]DriftItem, error) {
	var issues []DriftItem
	for _, bundleName := range profile.Manifest.Hub.Bundles {
		bundle, err := hub.LoadBundle(d.paths.BundlesDir(), bundleName)
		if err != nil {
			issues = append(issues, DriftItem{
				Type:     DriftHubMissing,
				ItemType: config.HubBundles,
				ItemName: bundleName,
			})
			continue
		}
		for _, member := range bundle.Members.AllComponents() {
			linkName := member.Name
			if member.Type == string(config.HubRules) {
				linkName = filepath.Base(member.Name)
				src := filepath.Join(d.paths.BundleDir(bundleName), member.Type, member.Name)
				if !ruleFileMatchesHarness(src, "claude") {
					continue
				}
			}
			dst := filepath.Join(profile.Path, member.Type, linkName)
			info, err := d.symMgr.Info(dst)
			if err != nil {
				return nil, err
			}
			if !info.Exists || info.IsBroken {
				issues = append(issues, DriftItem{
					Type:       DriftMissing,
					ItemType:   config.HubBundles,
					ItemName:   bundleName,
					BundleName: bundleName,
					MemberType: member.Type,
					MemberName: member.Name,
				})
			}
		}
	}
	return issues, nil
}

// Fix reconciles a profile to match its manifest, then relinks the accounts
// bound to it so they see entries the fix created.
func (d *Detector) Fix(profile *Profile, report *DriftReport, opts FixOptions) (*FixResult, error) {
	result, err := d.fix(profile, report, opts)
	if err == nil && !opts.DryRun {
		RefreshAccounts(d.paths, profile.Name)
	}
	return result, err
}

func (d *Detector) fix(profile *Profile, report *DriftReport, opts FixOptions) (*FixResult, error) {
	result := &FixResult{}

	// Separate hub_missing issues from others
	var hubMissingIssues []DriftItem
	var otherIssues []DriftItem
	for _, issue := range report.Issues {
		if issue.Type == DriftHubMissing {
			hubMissingIssues = append(hubMissingIssues, issue)
		} else {
			otherIssues = append(otherIssues, issue)
		}
	}

	// Handle hub_missing issues
	if len(hubMissingIssues) > 0 {
		var toRemove []DriftItem

		if opts.DryRun {
			// In dry-run, just report what would happen
			for _, issue := range hubMissingIssues {
				result.Actions = append(result.Actions, "remove from manifest: "+string(issue.ItemType)+"/"+issue.ItemName+" (hub item not found)")
			}
		} else if opts.Force {
			// Auto-remove all
			toRemove = hubMissingIssues
		} else if opts.ConfirmHubMissing != nil {
			// Ask for confirmation
			confirmed, err := opts.ConfirmHubMissing(hubMissingIssues)
			if err != nil {
				return result, err
			}
			toRemove = confirmed
		}

		// Remove confirmed items from manifest
		if len(toRemove) > 0 {
			for _, issue := range toRemove {
				profile.Manifest.RemoveHubItem(issue.ItemType, issue.ItemName)
				result.Actions = append(result.Actions, "removed from manifest: "+string(issue.ItemType)+"/"+issue.ItemName)
				result.RemovedItems = append(result.RemovedItems, issue)
			}

			// Save updated manifest
			if err := profile.Manifest.SaveTOML(profile.Path); err != nil {
				return result, err
			}
			result.ManifestUpdated = true
		}
	}

	// Fix other issues
	for _, issue := range otherIssues {
		action, err := d.fixIssue(profile, issue, opts.DryRun)
		if err != nil {
			return result, err
		}
		if action != "" {
			result.Actions = append(result.Actions, action)
		}
	}

	return result, nil
}

// fixIssue fixes a single drift issue
func (d *Detector) fixIssue(profile *Profile, issue DriftItem, dryRun bool) (string, error) {
	// Bundle member drift: symlink points into the bundle dir, not hub/<type>
	if issue.ItemType == config.HubBundles && issue.BundleName != "" {
		return d.fixBundleMemberIssue(profile, issue, dryRun)
	}

	linkName := issue.ItemName
	if issue.ItemType == config.HubRules {
		linkName = filepath.Base(issue.ItemName)
	}
	itemPath := filepath.Join(profile.Path, string(issue.ItemType), linkName)
	hubPath := d.paths.HubItemPath(issue.ItemType, issue.ItemName)

	switch issue.Type {
	case DriftMissing:
		action := "create symlink: " + itemPath + " -> " + hubPath
		if !dryRun {
			// Ensure hub item exists
			if _, err := os.Stat(hubPath); err != nil {
				return "", err
			}
			if err := d.symMgr.Create(itemPath, hubPath); err != nil {
				return "", err
			}
		}
		return action, nil

	case DriftExtra:
		action := "remove: " + itemPath
		if !dryRun {
			if err := os.RemoveAll(itemPath); err != nil {
				return "", err
			}
		}
		return action, nil

	case DriftBroken, DriftMismatched:
		action := "recreate symlink: " + itemPath + " -> " + hubPath
		if !dryRun {
			// Remove existing
			if err := os.Remove(itemPath); err != nil && !os.IsNotExist(err) {
				return "", err
			}
			// Check hub item exists
			if _, err := os.Stat(hubPath); err != nil {
				return "", err
			}
			// Create new symlink
			if err := d.symMgr.Create(itemPath, hubPath); err != nil {
				return "", err
			}
		}
		return action, nil
	}

	return "", nil
}

// fixBundleMemberIssue fixes a missing symlink for a bundle member.
func (d *Detector) fixBundleMemberIssue(profile *Profile, issue DriftItem, dryRun bool) (string, error) {
	linkName := issue.MemberName
	if issue.MemberType == string(config.HubRules) {
		linkName = filepath.Base(issue.MemberName)
	}
	itemPath := filepath.Join(profile.Path, issue.MemberType, linkName)
	srcPath := filepath.Join(d.paths.BundleDir(issue.BundleName), issue.MemberType, issue.MemberName)

	action := "create symlink: " + itemPath + " -> " + srcPath + " (bundle: " + issue.BundleName + ")"
	if !dryRun {
		if _, err := os.Stat(srcPath); err != nil {
			return "", err
		}
		if err := d.symMgr.Create(itemPath, srcPath); err != nil {
			return "", err
		}
	}
	return action, nil
}
