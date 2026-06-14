// Package main implements the agent-rollback CLI.
// It provides checkpoint creation, listing, diffing, restoring, and selective rollback
// for AI agent workspace changes.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/superops-team/agent-rollback/rollback"
)

var (
	version = "dev"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	// Global flags
	globalFlags := flag.NewFlagSet("global", flag.ContinueOnError)
	globalFlags.Usage = func() { printUsage() }
	cwdFlag := globalFlags.String("cwd", "", "working directory (default: current dir)")
	storeFlag := globalFlags.String("store", "", "store directory (default: .agent-rollback/)")
	jsonFlag := globalFlags.Bool("json", false, "output as JSON")
	yesFlag := globalFlags.Bool("yes", false, "skip confirmations")

	globalFlags.Parse(os.Args[1:])
	args := globalFlags.Args()

	if len(args) == 0 {
		printUsage()
		return
	}

	// Resolve workspace root
	workspaceRoot := *cwdFlag
	if workspaceRoot == "" {
		var err error
		workspaceRoot, err = os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: cannot determine working directory: %v\n", err)
			os.Exit(1)
		}
	}
	workspaceRoot, _ = filepath.Abs(workspaceRoot)

	// Resolve store root
	storeRoot := *storeFlag
	if storeRoot == "" {
		storeRoot = filepath.Join(workspaceRoot, rollback.DefaultStoreDir)
	}
	storeRoot, _ = filepath.Abs(storeRoot)

	store := rollback.NewStore(workspaceRoot, storeRoot)
	outputJSON := *jsonFlag
	skipConfirm := *yesFlag

	cmd := args[0]
	cmdArgs := args[1:]

	switch cmd {
	case "help", "--help", "-h":
		printUsage()

	case "version", "--version", "-v":
		fmt.Printf("agent-rollback %s\n", version)

	case "init":
		runInit(store, cmdArgs, outputJSON)

	case "checkpoint", "cp":
		runCheckpoint(store, cmdArgs, outputJSON)

	case "list", "ls":
		runList(store, cmdArgs, outputJSON)

	case "show":
		runShow(store, cmdArgs, outputJSON)

	case "diff":
		runDiff(store, cmdArgs, outputJSON)

	case "revert", "restore":
		runRevert(store, cmdArgs, outputJSON, skipConfirm)

	case "undo":
		runUndo(store, cmdArgs, outputJSON, skipConfirm)

	case "pin":
		runPin(store, cmdArgs, outputJSON)

	case "unpin":
		runUnpin(store, cmdArgs, outputJSON)

	case "prune":
		runPrune(store, cmdArgs, outputJSON, skipConfirm)

	case "log":
		runLog(store, cmdArgs, outputJSON)

	case "search":
		runSearch(store, cmdArgs, outputJSON)

	case "op":
		runOp(store, cmdArgs, outputJSON, skipConfirm)

	case "gc":
		runGC(store, outputJSON)

	case "info":
		runInfo(store, outputJSON)

	default:
		fmt.Fprintf(os.Stderr, "Error: unknown command %q\n\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	usage := `agent-rollback — the undo button for AI agent workspaces

Usage:
  agent-rollback <command> [options] [args]

Commands:
  init                          Initialize the rollback store
  checkpoint [label]            Create a checkpoint of the current workspace
  list, ls                      List all checkpoints (newest first)
  show <id>                     Show checkpoint details
  diff <from> [to]              Show differences between checkpoints
  revert, restore <id>          Restore workspace to a checkpoint
  undo [count]                  Undo the last N checkpoints (default: 1)
  pin <id> [name]               Pin a checkpoint (protect from prune)
  unpin <id>                    Unpin a checkpoint
  prune [options]               Delete old checkpoints
  log                           Show operation history
  search <query>                Search checkpoints by label/message
  op revert <op-id>             Selectively revert a single operation
  gc                            Run garbage collection on unreferenced objects
  info                          Show store statistics

Global Options:
  --cwd <dir>                   Working directory
  --store <dir>                 Store directory
  --json                        Output as JSON
  --yes                         Skip confirmations

Examples:
  agent-rollback init
  agent-rollback checkpoint "before refactor"
  agent-rollback list
  agent-rollback diff cp-before cp-after --patch
  agent-rollback revert cp-before --yes
  agent-rollback undo 2 --yes
  agent-rollback pin cp-good "known good"
  agent-rollback prune --keep-last 20 --keep-pinned --yes
`
	fmt.Println(usage)
}

// --- Command handlers ---

func runInit(store *rollback.Store, args []string, outputJSON bool) {
	if err := store.Initialize(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	result := map[string]interface{}{
		"status":    "initialized",
		"storeRoot": store.StoreRoot(),
		"workspace": store.WorkspaceRoot(),
	}

	output(result, outputJSON, "Store initialized at %s", store.StoreRoot())
}

func runCheckpoint(store *rollback.Store, args []string, outputJSON bool) {
	label := ""
	if len(args) > 0 {
		label = strings.Join(args, " ")
	}

	manifest, err := store.CreateCheckpoint(rollback.CheckpointOptions{
		Label:  label,
		Source: "manual",
		Dedupe: true,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	output(manifest, outputJSON, "Checkpoint created: %s", manifest.ID)
}

func runList(store *rollback.Store, args []string, outputJSON bool) {
	checkpoints, err := store.ListCheckpoints()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if outputJSON {
		data, _ := json.MarshalIndent(checkpoints, "", "  ")
		fmt.Println(string(data))
	} else {
		fmt.Println(rollback.FormatCheckpointsList(checkpoints, time.Now()))
	}
}

func runShow(store *rollback.Store, args []string, outputJSON bool) {
	if len(args) == 0 {
		fmt.Fprintf(os.Stderr, "Error: checkpoint ID required\n")
		os.Exit(1)
	}

	manifest, err := store.ShowCheckpoint(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	output(manifest, outputJSON, "")
}

func runDiff(store *rollback.Store, args []string, outputJSON bool) {
	fromID, toID, showPatch, err := parseDiffArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: <from-id> required, [to-id] optional\n")
		os.Exit(1)
	}

	diffs, err := store.DiffCheckpoints(fromID, toID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if showPatch {
		fromManifest, err := store.ShowCheckpoint(fromID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}

		var toManifest *rollback.Manifest
		if toID != "" {
			toManifest, err = store.ShowCheckpoint(toID)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
		} else {
			currentFiles, err := rollback.CurrentWorkspaceFiles(store.WorkspaceRoot())
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			toManifest = &rollback.Manifest{Files: currentFiles}
		}

		patch := store.FullPatch(fromManifest, toManifest)
		fmt.Print(patch)
	} else {
		if outputJSON {
			data, _ := json.MarshalIndent(diffs, "", "  ")
			fmt.Println(string(data))
		} else {
			fmt.Println(rollback.FormatDiffSummary(diffs))
		}
	}
}

func runRevert(store *rollback.Store, args []string, outputJSON, skipConfirm bool) {
	if len(args) == 0 {
		fmt.Fprintf(os.Stderr, "Error: checkpoint ID required\n")
		os.Exit(1)
	}

	id := args[0]
	force := false
	for _, a := range args[1:] {
		if a == "--force" || a == "-f" {
			force = true
		}
	}

	if !skipConfirm && !force {
		fmt.Printf("Restore workspace to checkpoint %s? [y/N] ", id)
		var response string
		fmt.Scanln(&response)
		if strings.ToLower(response) != "y" && strings.ToLower(response) != "yes" {
			fmt.Println("Cancelled.")
			return
		}
	}

	// Create safety checkpoint first
	safetyCP, err := store.CreateCheckpoint(rollback.CheckpointOptions{
		Label:  fmt.Sprintf("safety-before-revert-%s", id[:min(8, len(id))]),
		Source: "op-revert-safety",
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not create safety checkpoint: %v\n", err)
	} else {
		fmt.Printf("Safety checkpoint: %s\n", safetyCP.ID)
	}

	manifest, err := store.RestoreCheckpoint(id)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	output(map[string]interface{}{
		"status":           "restored",
		"checkpointId":     manifest.ID,
		"filesRestored":    len(manifest.Files),
		"safetyCheckpoint": safetyCheckpointID(safetyCP),
	}, outputJSON, "Restored to checkpoint %s (%d files)", manifest.ID, len(manifest.Files))
}

func parseDiffArgs(args []string) (string, string, bool, error) {
	var positional []string
	showPatch := false
	for _, arg := range args {
		switch arg {
		case "--patch", "-p":
			showPatch = true
		default:
			positional = append(positional, arg)
		}
	}

	if len(positional) < 1 {
		return "", "", false, fmt.Errorf("from checkpoint required")
	}
	if len(positional) > 2 {
		return "", "", false, fmt.Errorf("too many checkpoint arguments")
	}

	toID := ""
	if len(positional) == 2 {
		toID = positional[1]
	}
	return positional[0], toID, showPatch, nil
}

func safetyCheckpointID(manifest *rollback.Manifest) string {
	if manifest == nil {
		return ""
	}
	return manifest.ID
}

func runUndo(store *rollback.Store, args []string, outputJSON, skipConfirm bool) {
	count := 1
	if len(args) > 0 {
		n, err := strconv.Atoi(args[0])
		if err == nil {
			count = n
		}
	}

	if !skipConfirm {
		fmt.Printf("Undo last %d checkpoint(s)? [y/N] ", count)
		var response string
		fmt.Scanln(&response)
		if strings.ToLower(response) != "y" && strings.ToLower(response) != "yes" {
			fmt.Println("Cancelled.")
			return
		}
	}

	manifest, err := store.Undo(count)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	output(map[string]interface{}{
		"status":        "undone",
		"count":         count,
		"restoredTo":    manifest.ID,
		"filesRestored": len(manifest.Files),
	}, outputJSON, "Undone %d checkpoint(s), restored to %s", count, manifest.ID)
}

func runPin(store *rollback.Store, args []string, outputJSON bool) {
	if len(args) == 0 {
		fmt.Fprintf(os.Stderr, "Error: checkpoint ID required\n")
		os.Exit(1)
	}

	id := args[0]
	name := ""
	if len(args) > 1 {
		name = strings.Join(args[1:], " ")
	}

	if err := store.PinCheckpoint(id, name); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	output(map[string]interface{}{
		"status": "pinned",
		"id":     id,
		"name":   name,
	}, outputJSON, "Pinned checkpoint %s", id)
}

func runUnpin(store *rollback.Store, args []string, outputJSON bool) {
	if len(args) == 0 {
		fmt.Fprintf(os.Stderr, "Error: checkpoint ID required\n")
		os.Exit(1)
	}

	if err := store.UnpinCheckpoint(args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	output(map[string]interface{}{
		"status": "unpinned",
		"id":     args[0],
	}, outputJSON, "Unpinned checkpoint %s", args[0])
}

func runPrune(store *rollback.Store, args []string, outputJSON, skipConfirm bool) {
	opts := rollback.PruneOptions{
		KeepPinned: true,
	}

	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--keep-last="):
			n, _ := strconv.Atoi(strings.TrimPrefix(a, "--keep-last="))
			opts.KeepLast = n
		case strings.HasPrefix(a, "--keep-last"):
			if idx := strings.Index(a, "="); idx >= 0 {
				n, _ := strconv.Atoi(a[idx+1:])
				opts.KeepLast = n
			}
		case strings.HasPrefix(a, "--older-than="):
			d, err := rollback.ParseDuration(strings.TrimPrefix(a, "--older-than="))
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			opts.OlderThan = d
		case a == "--no-keep-pinned":
			opts.KeepPinned = false
		}
	}

	toDelete, err := store.PruneCheckpoints(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if len(toDelete) == 0 {
		fmt.Println("Nothing to prune.")
		return
	}

	if !skipConfirm {
		fmt.Printf("Delete %d checkpoint(s)? [y/N] ", len(toDelete))
		var response string
		fmt.Scanln(&response)
		if strings.ToLower(response) != "y" && strings.ToLower(response) != "yes" {
			fmt.Println("Cancelled.")
			return
		}
	}

	for _, id := range toDelete {
		if err := store.DeleteCheckpoint(id); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not delete %s: %v\n", id, err)
		}
	}

	// Run GC
	deleted, bytes, _ := store.CollectGarbage()

	output(map[string]interface{}{
		"status":         "pruned",
		"checkpoints":    len(toDelete),
		"objectsGC":      deleted,
		"bytesReclaimed": bytes,
	}, outputJSON, "Pruned %d checkpoint(s), GC removed %d objects (%d bytes)",
		len(toDelete), deleted, bytes)
}

func runLog(store *rollback.Store, args []string, outputJSON bool) {
	ops, err := store.ListOps()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if outputJSON {
		data, _ := json.MarshalIndent(ops, "", "  ")
		fmt.Println(string(data))
	} else {
		fmt.Println(rollback.FormatOpsLog(ops, time.Now()))
	}
}

func runSearch(store *rollback.Store, args []string, outputJSON bool) {
	if len(args) == 0 {
		fmt.Fprintf(os.Stderr, "Error: search query required\n")
		os.Exit(1)
	}

	query := strings.Join(args, " ")
	results, err := store.SearchCheckpoints(query)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if outputJSON {
		data, _ := json.MarshalIndent(results, "", "  ")
		fmt.Println(string(data))
	} else {
		fmt.Printf("Found %d checkpoint(s) matching %q:\n", len(results), query)
		fmt.Println(rollback.FormatCheckpointsList(results, time.Now()))
	}
}

func runOp(store *rollback.Store, args []string, outputJSON, skipConfirm bool) {
	if len(args) < 2 {
		fmt.Fprintf(os.Stderr, "Error: op <subcommand> <args>\nSubcommands: revert\n")
		os.Exit(1)
	}

	subCmd := args[0]
	switch subCmd {
	case "revert":
		if len(args) < 2 {
			fmt.Fprintf(os.Stderr, "Error: operation ID required\n")
			os.Exit(1)
		}
		runOpRevert(store, args[1:], outputJSON, skipConfirm)
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown op subcommand %q\n", subCmd)
		os.Exit(1)
	}
}

func runOpRevert(store *rollback.Store, args []string, outputJSON, skipConfirm bool) {
	opID := args[0]
	opts := rollback.SelectiveRevertOptions{
		OpID:         opID,
		CreateSafety: true,
	}

	for _, a := range args[1:] {
		switch a {
		case "--force", "-f":
			opts.Force = true
		case "--dry-run":
			opts.DryRun = true
		}
	}

	result, err := store.SelectiveRevert(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	output(result, outputJSON, rollback.FormatSelectiveRevertResult(result, time.Now()))
}

func runGC(store *rollback.Store, outputJSON bool) {
	deleted, bytes, err := store.CollectGarbage()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	output(map[string]interface{}{
		"status":         "gc-complete",
		"objectsDeleted": deleted,
		"bytesReclaimed": bytes,
	}, outputJSON, "GC: removed %d objects (%d bytes)", deleted, bytes)
}

func runInfo(store *rollback.Store, outputJSON bool) {
	count, _ := store.CheckpointCount()
	size, _ := store.StoreSize()

	result := map[string]interface{}{
		"workspaceRoot": store.WorkspaceRoot(),
		"storeRoot":     store.StoreRoot(),
		"checkpoints":   count,
		"storeSize":     size,
	}

	output(result, outputJSON, "Store: %s | Checkpoints: %d | Size: %s",
		store.StoreRoot(), count, formatBytes(size))
}

// --- Helpers ---

func output(data interface{}, outputJSON bool, textFormat string, textArgs ...interface{}) {
	if outputJSON {
		enc, err := json.MarshalIndent(data, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error marshaling JSON: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(string(enc))
	} else {
		if textFormat != "" {
			fmt.Printf(textFormat+"\n", textArgs...)
		}
	}
}

func formatBytes(b int64) string {
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
	)
	switch {
	case b >= GB:
		return fmt.Sprintf("%.1f GB", float64(b)/float64(GB))
	case b >= MB:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(MB))
	case b >= KB:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(KB))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
