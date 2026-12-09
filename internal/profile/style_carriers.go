package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

const (
	carrierGroupPi       = "pi"
	carrierGroupOpencode = "opencode"
	carrierGroupAgy      = "agy"
	carrierGroupOmp      = "omp:"
)

type carrierRecord struct {
	Group string `json:"group"`
	Hash  string `json:"hash"`
}

type carrierLedger struct {
	Follow   []string                 `json:"follow,omitempty"`
	Carriers map[string]carrierRecord `json:"carriers"`
}

func carrierLedgerPath(paths *config.Paths) string {
	return filepath.Join(paths.CcpDir, "state", "output-style-carriers.json")
}

var errCorruptLedger = errors.New("output-style ledger is not valid JSON")

func loadCarrierLedger(paths *config.Paths) (*carrierLedger, error) {
	ledger := &carrierLedger{Carriers: map[string]carrierRecord{}}
	data, err := os.ReadFile(carrierLedgerPath(paths))
	if err != nil {
		if os.IsNotExist(err) {
			return ledger, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, ledger); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", errCorruptLedger, carrierLedgerPath(paths), err)
	}
	if ledger.Carriers == nil {
		ledger.Carriers = map[string]carrierRecord{}
	}
	return ledger, nil
}

func updateCarrierLedger(paths *config.Paths, update func(*carrierLedger) error) (notes []string, err error) {
	unlock, err := lockCarrierLedger(paths)
	if err != nil {
		return nil, err
	}
	defer unlock()

	ledger, err := loadCarrierLedger(paths)
	if errors.Is(err, errCorruptLedger) {
		bak := carrierLedgerPath(paths) + ".bak"
		if renameErr := os.Rename(carrierLedgerPath(paths), bak); renameErr != nil {
			return nil, err
		}
		notes = append(notes, fmt.Sprintf("the output-style ledger was not valid JSON and was moved to %s; "+
			"ccp starts a new one. Carriers that still hold ccp's text are adopted again, any other is left alone "+
			"and reported; any legacy follow entry was cleared (run sync again if needed)", bak))
		ledger, err = &carrierLedger{Carriers: map[string]carrierRecord{}}, nil
	}
	if err != nil {
		return nil, err
	}
	before, _ := json.Marshal(ledger)
	updateErr := update(ledger)
	after, _ := json.Marshal(ledger)
	if string(before) != string(after) {
		if saveErr := ledger.save(paths); saveErr != nil && updateErr == nil {
			updateErr = saveErr
		}
	}
	return notes, updateErr
}

func RepairStyleLedger(paths *config.Paths) ([]string, error) {
	if _, err := loadCarrierLedger(paths); !errors.Is(err, errCorruptLedger) {
		return nil, nil
	}
	return updateCarrierLedger(paths, func(*carrierLedger) error { return nil })
}

var carrierLockWait = 5 * time.Second

func lockCarrierLedger(paths *config.Paths) (unlock func(), err error) {
	lock := carrierLedgerPath(paths) + ".lock"
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(carrierLockWait)
	for {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			f.Close()
			return func() { os.Remove(lock) }, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		if info, statErr := os.Stat(lock); statErr == nil && time.Since(info.ModTime()) > time.Minute {
			os.Remove(lock)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another ccp is updating %s; if none is running, remove %s", carrierLedgerPath(paths), lock)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (l *carrierLedger) save(paths *config.Paths) error {
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(carrierLedgerPath(paths), string(data)+"\n")
}

func (l *carrierLedger) follows(group string) bool { return slices.Contains(l.Follow, group) }

func clearCarrierFollow(paths *config.Paths, group string) error {
	_, err := updateCarrierLedger(paths, func(ledger *carrierLedger) error {
		filtered := make([]string, 0, len(ledger.Follow))
		for _, g := range ledger.Follow {
			if g != group {
				filtered = append(filtered, g)
			}
		}
		ledger.Follow = filtered
		if len(filtered) == 0 {
			ledger.Follow = nil
		}
		return nil
	})
	return err
}

type carrierAction int

const (
	carrierNothing carrierAction = iota
	carrierWrite
	carrierRemove
	carrierAdopt
	carrierEdited
	carrierOccupied
	carrierForget
)

func carrierPlan(path, want string, rec carrierRecord, recorded bool) (carrierAction, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if want != "" {
			return carrierWrite, nil
		}
		if recorded {
			return carrierForget, nil
		}
		return carrierNothing, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		if want == "" && !recorded {
			return carrierNothing, nil
		}
		return carrierOccupied, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	owned := recorded && rec.Hash == hashOf(data)
	switch {
	case want != "" && string(data) == want:
		if owned {
			return carrierNothing, nil
		}
		return carrierAdopt, nil
	case owned && want == "":
		return carrierRemove, nil
	case owned:
		return carrierWrite, nil
	case recorded:
		return carrierEdited, nil
	case want == "":
		return carrierNothing, nil
	default:
		return carrierOccupied, nil
	}
}

func styleWant(p *Profile) (want string, sel StyleSelection, ok bool) {
	sel = ActiveOutputStyle(p)
	if sel.Unknown {
		return "", sel, false
	}
	if sel.Style != nil {
		want = outputStyleCarrier(p, sel.Style)
	}
	return want, sel, true
}

func syncStyleCarriers(paths *config.Paths, p *Profile, group, path string) (lines []string, owned bool, err error) {
	want, sel, ok := styleWant(p)
	if !ok {
		return []string{fmt.Sprintf("%s: %s", filepath.Base(path), sel.Note)}, false, nil
	}
	notes, err := updateCarrierLedger(paths, func(ledger *carrierLedger) error {
		targets := []string{path}
		for _, recorded := range sortedKeys(ledger.Carriers) {
			if ledger.Carriers[recorded].Group == group && recorded != path {
				targets = append(targets, recorded)
			}
		}
		for _, target := range targets {
			label := target
			if target == path {
				label = filepath.Base(target)
			} else if _, err := os.Stat(filepath.Dir(target)); err != nil {
				continue
			}
			rec, recorded := ledger.Carriers[target]
			foreignOwner := recorded && rec.Group != "" && rec.Group != group
			action := carrierOccupied
			if !foreignOwner {
				var err error
				if action, err = carrierPlan(target, want, rec, recorded); err != nil {
					return err
				}
			}
			switch action {
			case carrierWrite:
				if err := writeFileAtomic(target, want); err != nil {
					return err
				}
				ledger.Carriers[target] = carrierRecord{Group: group, Hash: hashOf([]byte(want))}
				lines = append(lines, fmt.Sprintf("%s (output style '%s', %s in every session)", label, sel.Style.Name, ompHumanSize(len(want))))
			case carrierAdopt:
				ledger.Carriers[target] = carrierRecord{Group: group, Hash: hashOf([]byte(want))}
			case carrierForget:
				delete(ledger.Carriers, target)
			case carrierRemove:
				if err := os.Remove(target); err != nil {
					return err
				}
				delete(ledger.Carriers, target)
				reason := "profile selects no linked output style"
				if sel.Note != "" {
					reason = sel.Note
				}
				lines = append(lines, fmt.Sprintf("%s (removed: %s)", label, reason))
			case carrierEdited:
				delete(ledger.Carriers, target)
				lines = append(lines, fmt.Sprintf("%s: left alone — edited by hand since ccp wrote it; remove it to let ccp manage it", label))
			case carrierOccupied:
				if !foreignOwner {
					delete(ledger.Carriers, target)
				}
				if want != "" {
					if foreignOwner {
						lines = append(lines, fmt.Sprintf("%s: occupied by another harness (%s) — output style '%s' not carried", label, rec.Group, sel.Style.Name))
					} else {
						lines = append(lines, fmt.Sprintf("%s: occupied by a file ccp did not write (or wrote before its ledger was lost) — output style '%s' not carried", label, sel.Style.Name))
					}
				}
			}
		}
		rec, ok := ledger.Carriers[path]
		owned = ok && rec.Group == group
		return nil
	})
	lines = append(notes, lines...)
	if sel.Note != "" && len(lines) == 0 && want == "" {
		lines = append(lines, fmt.Sprintf("%s: %s", filepath.Base(path), sel.Note))
	}
	return lines, owned, err
}

func styleCarrierStatus(paths *config.Paths, p *Profile, path string) (line string, stale, occupied bool, err error) {
	file := filepath.Base(path)
	want, sel, ok := styleWant(p)
	if !ok {
		return "", false, false, nil
	}
	ledger, err := loadCarrierLedger(paths)
	if errors.Is(err, errCorruptLedger) {
		return file + ": ownership unknown — the output-style ledger is not valid JSON; the next sync repairs it", true, false, nil
	}
	if err != nil {
		return "", false, false, err
	}
	rec, recorded := ledger.Carriers[path]
	action, err := carrierPlan(path, want, rec, recorded)
	if err != nil {
		return "", false, false, err
	}
	switch action {
	case carrierWrite:
		if _, statErr := os.Lstat(path); os.IsNotExist(statErr) {
			return fmt.Sprintf("%s missing (output style '%s')", file, sel.Style.Name), true, false, nil
		}
		return fmt.Sprintf("%s outdated (output style '%s')", file, sel.Style.Name), true, false, nil
	case carrierRemove:
		return fmt.Sprintf("%s left over (profile selects no linked output style)", file), true, false, nil
	case carrierEdited:
		return file + " (edited by hand)", false, true, nil
	case carrierOccupied:
		return file, false, true, nil
	case carrierAdopt, carrierNothing:
		if want != "" {
			return fmt.Sprintf("%s (output style '%s')", file, sel.Style.Name), false, false, nil
		}
	}
	return "", false, false, nil
}

// StyleCarrier is one carrier ccp still owns, with the hash that proves it.
type StyleCarrier struct {
	Path string
	hash string
}

func OwnedStyleCarriers(paths *config.Paths, prefix string) ([]StyleCarrier, error) {
	ledger, err := loadCarrierLedger(paths)
	if err != nil {
		return nil, err
	}
	var owned []StyleCarrier
	for _, path := range sortedKeys(ledger.Carriers) {
		rec := ledger.Carriers[path]
		if !strings.HasPrefix(rec.Group, prefix) {
			continue
		}
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			if data, err := os.ReadFile(path); err == nil && hashOf(data) == rec.Hash {
				owned = append(owned, StyleCarrier{Path: path, hash: rec.Hash})
			}
		}
	}
	return owned, nil
}

func RemoveStyleCarriers(carriers []StyleCarrier) (removed, kept []string) {
	files := make([]hashedFile, len(carriers))
	for i, c := range carriers {
		files[i] = hashedFile{path: c.Path, hash: c.hash}
	}
	removed, kept = removeHashedFiles(files)
	return removed, kept
}

func retireStyleCarrierGroup(paths *config.Paths, group, keepPath string, checkSafe func(path string) string) (removed, edited, notes []string, err error) {
	_, err = updateCarrierLedger(paths, func(ledger *carrierLedger) error {
		for _, target := range sortedKeys(ledger.Carriers) {
			rec := ledger.Carriers[target]
			if rec.Group != group || (keepPath != "" && SamePath(target, keepPath)) {
				continue
			}
			if checkSafe != nil {
				if note := checkSafe(target); note != "" {
					notes = append(notes, note)
					delete(ledger.Carriers, target)
					continue
				}
			}
			info, statErr := os.Lstat(target)
			if os.IsNotExist(statErr) {
				delete(ledger.Carriers, target)
				continue
			}
			if statErr != nil {
				return statErr
			}
			if !info.Mode().IsRegular() {
				edited = append(edited, target)
				delete(ledger.Carriers, target)
				continue
			}
			data, readErr := os.ReadFile(target)
			if os.IsNotExist(readErr) {
				delete(ledger.Carriers, target)
				continue
			}
			if readErr != nil {
				return readErr
			}
			if hashOf(data) != rec.Hash {
				edited = append(edited, target)
				delete(ledger.Carriers, target)
				continue
			}
			if rmErr := os.Remove(target); rmErr != nil && !os.IsNotExist(rmErr) {
				return rmErr
			}
			removed = append(removed, target)
			delete(ledger.Carriers, target)
		}
		return nil
	})
	return removed, edited, notes, err
}

func forgetStyleCarriers(paths *config.Paths, removed []string) error {
	if len(removed) == 0 {
		return nil
	}
	_, err := updateCarrierLedger(paths, func(ledger *carrierLedger) error {
		for _, path := range removed {
			delete(ledger.Carriers, path)
		}
		return nil
	})
	return err
}
