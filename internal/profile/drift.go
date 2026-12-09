package profile

import (
	"os"
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
	"github.com/samhvw8/claude-code-profile/internal/hub"
	"github.com/samhvw8/claude-code-profile/internal/symlink"
)

// DriftType represents the type of configuration drift.
type DriftType string

const (
	DriftMissing    DriftType = "missing"
	DriftExtra      DriftType = "extra"
	DriftBroken     DriftType = "broken"
	DriftMismatched DriftType = "mismatched"
	DriftHubMissing DriftType = "hub_missing"
)

// DriftItem represents a single drift issue.
type DriftItem struct {
	Type       DriftType
	ItemType   config.HubItemType
	ItemName   string
	Expected   string
	Actual     string
	BundleName string
	MemberType string
	MemberName string
}

// DriftReport contains all drift issues for a profile.
type DriftReport struct {
	Profile string
	Issues  []DriftItem
}

func (r *DriftReport) HasDrift() bool { return len(r.Issues) > 0 }

func (r *DriftReport) IssuesByType() map[DriftType][]DriftItem {
	result := make(map[DriftType][]DriftItem)
	for _, issue := range r.Issues {
		result[issue.Type] = append(result[issue.Type], issue)
	}
	return result
}

// FixOptions configures the fix behavior.
type FixOptions struct {
	DryRun            bool
	Force             bool
	ConfirmHubMissing func(items []DriftItem) ([]DriftItem, error)
}

// FixResult contains the result of a fix operation.
type FixResult struct {
	Actions         []string
	ManifestUpdated bool
	RemovedItems    []DriftItem
}

// Detector detects configuration drift.
type Detector struct {
	paths  *config.Paths
	symMgr *symlink.Manager
}

// NewDetector creates a new drift detector.
func NewDetector(paths *config.Paths) *Detector {
	return &Detector{paths: paths, symMgr: symlink.New()}
}

// Detect checks a profile for configuration drift.
func (d *Detector) Detect(profile *Profile) (*DriftReport, error) {
	if err := checkProfileItemDirs(profile.Path); err != nil {
		return nil, err
	}
	report := &DriftReport{Profile: profile.Name}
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
	bundleIssues, err := d.detectBundleDrift(profile)
	if err != nil {
		return nil, err
	}
	report.Issues = append(report.Issues, bundleIssues...)
	return report, nil
}

func (d *Detector) detectItemTypeDrift(profile *Profile, itemType config.HubItemType) ([]DriftItem, error) {
	var issues []DriftItem
	manifestItems := make(map[string]bool)
	manifestLinkNames := make(map[string]bool)
	for _, name := range profile.Manifest.GetHubItems(itemType) {
		manifestItems[name] = true
		if itemType != config.HubRules || ruleFileMatchesHarness(d.paths.HubItemPath(itemType, name), "claude") {
			manifestLinkNames[ruleLinkName(itemType, name)] = true
		}
	}
	for linkName := range d.bundleMemberLinkNames(profile, itemType) {
		manifestLinkNames[linkName] = true
	}

	itemDir := filepath.Join(profile.Path, string(itemType))
	for name := range manifestItems {
		hubPath := d.paths.HubItemPath(itemType, name)
		if _, err := os.Stat(hubPath); os.IsNotExist(err) {
			issues = append(issues, DriftItem{Type: DriftHubMissing, ItemType: itemType, ItemName: name})
			continue
		}
		if itemType == config.HubRules && !ruleFileMatchesHarness(hubPath, "claude") {
			continue
		}
		itemPath := filepath.Join(itemDir, ruleLinkName(itemType, name))
		info, err := d.symMgr.Info(itemPath)
		if err != nil {
			return nil, err
		}
		if !info.Exists {
			issues = append(issues, DriftItem{Type: DriftMissing, ItemType: itemType, ItemName: name})
			continue
		}
		if info.IsSymlink {
			if info.IsBroken {
				issues = append(issues, DriftItem{Type: DriftBroken, ItemType: itemType, ItemName: name, Actual: info.Target})
				continue
			}
			if valid, err := d.symMgr.Validate(itemPath, hubPath); err != nil {
				return nil, err
			} else if !valid {
				issues = append(issues, DriftItem{Type: DriftMismatched, ItemType: itemType, ItemName: name, Expected: hubPath, Actual: info.Target})
			}
		}
	}

	entries, err := os.ReadDir(itemDir)
	if err != nil {
		if os.IsNotExist(err) {
			return issues, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name[0] == '.' || !ccpMayRemove(d.paths, itemType, filepath.Join(itemDir, name)) || manifestLinkNames[name] {
			continue
		}
		issues = append(issues, DriftItem{Type: DriftExtra, ItemType: itemType, ItemName: name})
	}
	return issues, nil
}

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
			links[ruleLinkName(itemType, member.Name)] = filepath.Join(paths.BundleDir(bundleName), member.Type, member.Name)
		}
	}
	return links
}

func (d *Detector) detectBundleDrift(profile *Profile) ([]DriftItem, error) {
	var issues []DriftItem
	for _, bundleName := range profile.Manifest.Hub.Bundles {
		bundle, err := hub.LoadBundle(d.paths.BundlesDir(), bundleName)
		if err != nil {
			issues = append(issues, DriftItem{Type: DriftHubMissing, ItemType: config.HubBundles, ItemName: bundleName})
			continue
		}
		for _, member := range bundle.Members.AllComponents() {
			itemType := config.HubItemType(member.Type)
			if itemType == config.HubRules && !ruleFileMatchesHarness(filepath.Join(d.paths.BundleDir(bundleName), member.Type, member.Name), "claude") {
				continue
			}
			dst := filepath.Join(profile.Path, member.Type, ruleLinkName(itemType, member.Name))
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

// Fix reconciles a profile to match its manifest and refreshes bound accounts.
func (d *Detector) Fix(profile *Profile, report *DriftReport, opts FixOptions) (*FixResult, error) {
	result, err := d.fix(profile, report, opts)
	if err == nil && !opts.DryRun {
		RefreshAccounts(d.paths, profile.Name)
	}
	return result, err
}

func (d *Detector) fix(profile *Profile, report *DriftReport, opts FixOptions) (*FixResult, error) {
	result := &FixResult{}
	var hubMissingIssues, otherIssues []DriftItem
	for _, issue := range report.Issues {
		if issue.Type == DriftHubMissing {
			hubMissingIssues = append(hubMissingIssues, issue)
		} else {
			otherIssues = append(otherIssues, issue)
		}
	}

	if len(hubMissingIssues) > 0 {
		var toRemove []DriftItem
		switch {
		case opts.DryRun:
			for _, issue := range hubMissingIssues {
				result.Actions = append(result.Actions, "remove from manifest: "+string(issue.ItemType)+"/"+issue.ItemName+" (hub item not found)")
			}
		case opts.Force:
			toRemove = hubMissingIssues
		case opts.ConfirmHubMissing != nil:
			confirmed, err := opts.ConfirmHubMissing(hubMissingIssues)
			if err != nil {
				return result, err
			}
			toRemove = confirmed
		}
		if len(toRemove) > 0 {
			for _, issue := range toRemove {
				profile.Manifest.RemoveHubItem(issue.ItemType, issue.ItemName)
				result.Actions = append(result.Actions, "removed from manifest: "+string(issue.ItemType)+"/"+issue.ItemName)
				result.RemovedItems = append(result.RemovedItems, issue)
			}
			if err := profile.Manifest.SaveTOML(profile.Path); err != nil {
				return result, err
			}
			result.ManifestUpdated = true
		}
	}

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

func (d *Detector) ensureSymlink(dst, src string) error {
	if _, err := os.Stat(src); err != nil {
		return err
	}
	return d.symMgr.Create(dst, src)
}

func (d *Detector) fixIssue(profile *Profile, issue DriftItem, dryRun bool) (string, error) {
	if issue.ItemType == config.HubBundles && issue.BundleName != "" {
		itemType := config.HubItemType(issue.MemberType)
		itemPath := filepath.Join(profile.Path, issue.MemberType, ruleLinkName(itemType, issue.MemberName))
		srcPath := filepath.Join(d.paths.BundleDir(issue.BundleName), issue.MemberType, issue.MemberName)
		action := "create symlink: " + itemPath + " -> " + srcPath + " (bundle: " + issue.BundleName + ")"
		if !dryRun {
			if err := d.ensureSymlink(itemPath, srcPath); err != nil {
				return "", err
			}
		}
		return action, nil
	}

	itemPath := filepath.Join(profile.Path, string(issue.ItemType), ruleLinkName(issue.ItemType, issue.ItemName))
	hubPath := d.paths.HubItemPath(issue.ItemType, issue.ItemName)
	switch issue.Type {
	case DriftMissing:
		action := "create symlink: " + itemPath + " -> " + hubPath
		if !dryRun {
			if err := d.ensureSymlink(itemPath, hubPath); err != nil {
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
			if err := os.Remove(itemPath); err != nil && !os.IsNotExist(err) {
				return "", err
			}
			if err := d.ensureSymlink(itemPath, hubPath); err != nil {
				return "", err
			}
		}
		return action, nil
	}
	return "", nil
}
