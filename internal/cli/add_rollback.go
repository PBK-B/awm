package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pbk-b/awm/internal/gitutil"
)

const gitmodulesPath = ".gitmodules"

type addFileState struct {
	data []byte
	mode os.FileMode
	err  error
}

type addIndexState struct {
	entry string
	err   error
}

type submoduleRegistration struct {
	gitmodules      addFileState
	gitmodulesIndex addIndexState
	gitlink         addIndexState
	config          map[string][]string
	configErr       error
}

func readSubmoduleRegistration(path string) submoduleRegistration {
	config, err := readSubmoduleConfig()
	return submoduleRegistration{
		gitmodules:      readAddFile(),
		gitmodulesIndex: readAddIndex(gitmodulesPath),
		gitlink:         readAddIndex(path),
		config:          config,
		configErr:       err,
	}
}

type submoduleAddState struct {
	submoduleRegistration
	modulesParent   string
	existingModules []os.DirEntry
	modulesErr      error
	worktreeErr     error
}

func captureSubmoduleAddState(path string, gitArgs []string) submoduleAddState {
	state := submoduleAddState{submoduleRegistration: readSubmoduleRegistration(path)}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		state.worktreeErr = err
		if err == nil {
			state.worktreeErr = fmt.Errorf("worktree existed before add")
		}
	}
	name := path
	for i := 0; i < len(gitArgs); i++ {
		arg := gitArgs[i]
		if arg == "--" {
			break
		}
		key, value, attached := strings.Cut(arg, "=")
		switch key {
		case "--name", "--reference", "--ref-format", "--depth", "--branch", "-b":
			if !attached && i+1 < len(gitArgs) {
				i++
				value = gitArgs[i]
			}
			if key == "--name" {
				name = value
			}
		}
	}
	dir, err := submoduleGitDir(name)
	if err != nil {
		state.modulesErr = err
		return state
	}
	// Git can append a numeric suffix when --force encounters a name in use.
	state.modulesParent = filepath.Dir(dir)
	state.existingModules, state.modulesErr = os.ReadDir(state.modulesParent)
	if errors.Is(state.modulesErr, os.ErrNotExist) {
		state.modulesErr = nil
	}
	return state
}

type addedSubmodule struct {
	submoduleRegistration
	name         string
	gitDir       string
	head         string
	gitDirInfo   os.FileInfo
	worktreeInfo os.FileInfo
	err          error
}

func captureAddedSubmodule(path string) addedSubmodule {
	added := addedSubmodule{submoduleRegistration: readSubmoduleRegistration(path)}
	root, err := gitutil.Output("rev-parse", "--path-format=absolute", "--git-path", "modules")
	if err != nil {
		added.err = err
		return added
	}
	added.gitDir, err = gitutil.Output("-C", path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		added.err = err
		return added
	}
	name, err := filepath.Rel(root, added.gitDir)
	if err != nil || !filepath.IsLocal(name) || name == "." {
		added.err = fmt.Errorf("cannot identify submodule name from Git directory %q", added.gitDir)
		return added
	}
	added.name = filepath.ToSlash(name)
	added.head, err = gitutil.Output("-C", path, "rev-parse", "HEAD")
	if err != nil {
		added.err = err
		return added
	}
	added.gitDirInfo, err = os.Lstat(added.gitDir)
	if err != nil {
		added.err = err
		return added
	}
	added.worktreeInfo, added.err = os.Lstat(path)
	return added
}

func rollbackSubmoduleAdd(path string, before submoduleAddState, added addedSubmodule) error {
	indexErr := restoreAddIndex(path, before.gitlink, added.gitlink)
	modulesIndexErr := restoreAddIndex(gitmodulesPath, before.gitmodulesIndex, added.gitmodulesIndex)
	modulesErr := restoreAddFile(before.gitmodules, added.gitmodules)
	configErr := restoreSubmoduleConfig(before, added)
	var dirsErr error
	if indexErr != nil || before.gitlink.entry != "" {
		dirsErr = fmt.Errorf("retained submodule directory %s because it may still be referenced by the index", path)
	} else {
		dirsErr = removeAddedSubmoduleDirs(path, before, added)
	}
	return errors.Join(indexErr, modulesIndexErr, modulesErr, configErr, dirsErr)
}

func readAddFile() addFileState {
	info, err := os.Lstat(gitmodulesPath)
	if errors.Is(err, os.ErrNotExist) {
		return addFileState{}
	}
	if err != nil {
		return addFileState{err: err}
	}
	if !info.Mode().IsRegular() {
		return addFileState{err: fmt.Errorf("not a regular file")}
	}
	data, err := os.ReadFile(gitmodulesPath)
	return addFileState{data: data, mode: info.Mode(), err: err}
}

func restoreAddFile(before, added addFileState) error {
	err := errors.Join(before.err, added.err)
	if err == nil {
		current := readAddFile()
		switch {
		case current.err != nil:
			err = current.err
		case current.mode == before.mode && bytes.Equal(current.data, before.data):
			return nil
		case current.mode != added.mode || !bytes.Equal(current.data, added.data):
			err = fmt.Errorf("changed during add")
		case before.mode == 0:
			err = os.Remove(gitmodulesPath)
		default:
			err = os.WriteFile(gitmodulesPath, before.data, before.mode.Perm())
		}
	}
	if err != nil {
		return fmt.Errorf("restore working tree %s: %w", gitmodulesPath, err)
	}
	return nil
}

func readAddIndex(path string) addIndexState {
	entry, err := gitutil.Output("--literal-pathspecs", "ls-files", "--stage", "--", path)
	return addIndexState{entry: entry, err: err}
}

func restoreAddIndex(path string, before, added addIndexState) error {
	if err := restoreAddIndexEntry(path, before, added); err != nil {
		return fmt.Errorf("restore index entry %s: %w", path, err)
	}
	return nil
}

func restoreAddIndexEntry(path string, before, added addIndexState) error {
	current := readAddIndex(path)
	if err := errors.Join(before.err, added.err, current.err); err != nil {
		return err
	}
	if current.entry == before.entry {
		return nil
	}
	if current.entry != added.entry {
		return fmt.Errorf("changed during add")
	}
	if path != gitmodulesPath && current.entry != "" && !strings.HasPrefix(current.entry, "160000 ") {
		return fmt.Errorf("expected a gitlink")
	}
	if before.entry == "" {
		return gitutil.Run("update-index", "--force-remove", "--", path)
	}
	entry, _, _ := strings.Cut(before.entry, "\t")
	fields := strings.Fields(entry)
	if len(fields) != 3 || fields[2] != "0" || strings.Contains(before.entry, "\n") {
		return fmt.Errorf("cannot restore an unmerged index entry")
	}
	return gitutil.Run("update-index", "--cacheinfo", strings.Join([]string{fields[0], fields[1], path}, ","))
}

func readSubmoduleConfig() (map[string][]string, error) {
	out, err := gitutil.Output("config", "--local", "--null", "--get-regexp", `^submodule\..*\.(url|active)$`)
	var exitErr *exec.ExitError
	if err != nil && !(errors.As(err, &exitErr) && exitErr.ExitCode() == 1) {
		return nil, err
	}
	values := make(map[string][]string)
	for _, entry := range strings.Split(out, "\x00") {
		if key, value, ok := strings.Cut(entry, "\n"); ok {
			values[key] = append(values[key], value)
		} else if entry != "" {
			values[entry] = append(values[entry], "true")
		}
	}
	return values, nil
}

func restoreSubmoduleConfig(before submoduleAddState, added addedSubmodule) error {
	if added.name == "" {
		return fmt.Errorf("restore submodule configuration: %w", added.err)
	}
	current, err := readSubmoduleConfig()
	if err := errors.Join(err, before.configErr, added.configErr); err != nil {
		return fmt.Errorf("restore configuration for submodule %q: %w", added.name, err)
	}
	var failures []error
	for _, suffix := range []string{".url", ".active"} {
		key := "submodule." + added.name + suffix
		if err := restoreSubmoduleConfigKey(key, before.config[key], added.config[key], current[key]); err != nil {
			failures = append(failures, fmt.Errorf("restore Git configuration %s: %w", key, err))
		}
	}
	return errors.Join(failures...)
}

func restoreSubmoduleConfigKey(key string, before, added, current []string) error {
	if slices.Equal(current, before) {
		return nil
	}
	if len(current) != 0 {
		if !slices.Equal(current, added) {
			return fmt.Errorf("changed during add")
		}
		if err := gitutil.Run("config", "--local", "--unset-all", key); err != nil {
			return err
		}
	}
	for _, value := range before {
		if err := gitutil.Run("config", "--local", "--add", key, value); err != nil {
			return err
		}
	}
	return nil
}

func removeAddedSubmoduleDirs(path string, before submoduleAddState, added addedSubmodule) error {
	if added.err != nil {
		return fmt.Errorf("identify directories for %s: %w", path, added.err)
	}
	if before.worktreeErr != nil {
		return fmt.Errorf("cannot remove worktree %s: %w", path, before.worktreeErr)
	}
	if err := removeAddedWorktree(path, added); err != nil {
		return fmt.Errorf("remove submodule worktree %s (Git directory %s retained): %w", path, added.gitDir, err)
	}
	if before.modulesErr != nil || filepath.Dir(added.gitDir) != before.modulesParent {
		return fmt.Errorf("cannot determine whether Git directory %s existed before add", added.gitDir)
	}
	for _, entry := range before.existingModules {
		if strings.EqualFold(entry.Name(), filepath.Base(added.gitDir)) {
			return nil
		}
	}
	if err := removeAddedDirectory(added.gitDir, added.gitDirInfo); err != nil {
		return fmt.Errorf("remove submodule Git directory %s: %w", added.gitDir, err)
	}
	return nil
}

func removeAddedWorktree(path string, added addedSubmodule) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(info, added.worktreeInfo) || !info.IsDir() {
		return fmt.Errorf("directory changed during add")
	}
	// A Git command would otherwise fall back to the parent repository if .git disappeared.
	if _, err := os.Lstat(filepath.Join(path, ".git")); err != nil {
		return err
	}
	gitDir, err := gitutil.Output("-C", path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	if gitDir != added.gitDir {
		return fmt.Errorf("Git directory changed during add")
	}
	head, err := gitutil.Output("-C", path, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if head != added.head {
		return fmt.Errorf("checkout commit changed during add")
	}
	status, err := gitutil.Output("-C", path, "status", "--porcelain", "--untracked-files=all", "--ignored")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("worktree has local changes")
	}
	return removeAddedDirectory(path, added.worktreeInfo)
}

func removeAddedDirectory(path string, created os.FileInfo) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(info, created) || !info.IsDir() {
		return fmt.Errorf("directory changed during add")
	}
	return os.RemoveAll(path)
}
