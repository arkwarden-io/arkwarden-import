// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/export"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// exportFlags are the values of the flags of export that shape a document.
type exportFlags struct {
	document      string
	command       string
	requestID     string
	entryPoint    string
	mcpClient     string
	mcpElicited   bool
	dropTags      []string
	dropAllTags   bool
	dropAddresses bool
	hashIDs       bool
	hashKeyFile   string
	repoURL       string
	commitSHA     string
	startedAt     string
	finishedAt    string
	configFile    string
	selection     string
}

func newExportCmd() *cobra.Command {
	var (
		f           exportFlags
		outFile     string
		outFlag     string
		printSchema bool
	)
	cmd := &cobra.Command{
		Use:   "export [output-directory]",
		Short: "Write the metadata of an import that a control plane may receive (default directory: " + report.DefaultOut + ")",
		Long: "Write one JSON document of the metadata of an import, from the report in its\n" +
			"output directory (default: " + report.DefaultOut + ") and the inventory discover saved there:\n" +
			"inventory (each resource's type, ID, account and who manages it, with tags),\n" +
			"ocsf-inventory (the same resources as OCSF 1.9.0 events, with the configuration\n" +
			"that manages each one), run (command, outcome and, for an import, exit code and\n" +
			"counts), gate (each check of the verification gate, with reason codes) or\n" +
			"ocsf-findings (the checks of the gate that failed or were skipped, for each root, as\n" +
			"OCSF 1.9.0 Detection Findings, with their reason codes).\n" +
			"Nothing is uploaded and no\n" +
			"network call is made: the document goes to standard output, or to --out-file,\n" +
			"for you to send or keep.\n" +
			"No document holds an attribute or a value, and only the drift summary, the\n" +
			"graph and the OCSF inventory hold addresses (the latter also the paths of the roots), and the\n" +
			"OCSF findings only the paths of the roots. Tags\n" +
			"whose key or value looks like a secret are dropped; --drop-tag\n" +
			"and --drop-tags drop more, and --hash-ids\n" +
			"replaces IDs and names with HMAC-SHA256 hashes under a key only you hold.\n" +
			"The report holds no times, so pass --started-at and --finished-at (RFC 3339) to\n" +
			"put them in the run document; --finished-at is also the inventory's\n" +
			"generated_at, which is when the report the document is made from was written\n" +
			"without it.\n" +
			"The run document describes the run the output directory's report is of: an\n" +
			"import's report.json, or, if it has none, the drift report drift.json; --command\n" +
			"names the one to describe when it has both (default: import). --command\n" +
			"incremental describes an import that added to the roots it found, from the same\n" +
			"report, with the import's fields. --command discover\n" +
			"describes a discover run, from the inventories it saved, and with the\n" +
			"ocsf-inventory document, which then says who manages each resource the selection\n" +
			"file (--selection, default selection.yaml in the output directory, if it has one)\n" +
			"gives a reason for leaving out, and nothing of the others;\n" +
			"--command verify describes a verify run, from verify.json, and with the gate\n" +
			"and ocsf-findings documents. --request-id puts the ID a control plane gave to ask for the run into\n" +
			"the run document.\n" +
			"The run document also says how the run was started (--entry-point; cli unless the\n" +
			"MCP server left a note for it) and, in GitHub Actions, the actor, workflow run ID\n" +
			"and job ID (GITHUB_ACTOR, GITHUB_RUN_ID, GITHUB_JOB): never a token.\n" +
			"drift-summary counts the changes drift.json lists, by root, environment,\n" +
			"outcome and resource type, with the addresses of the resources that changed\n" +
			"and never a value: --hash-ids hashes the addresses, and --drop-addresses leaves\n" +
			"them out of the documents that have them.\n" +
			"The OCSF inventory and the OCSF findings name the repository and the commit the\n" +
			"configuration is in if you pass --repo-url and --commit-sha, or, for those\n" +
			"documents, if GitHub Actions\n" +
			"sets GITHUB_SERVER_URL, GITHUB_REPOSITORY and GITHUB_SHA. With --config, the\n" +
			"import's configuration file, it also names where each root's state is, from\n" +
			"the file's backend: hashed with --hash-ids, and left out with --drop-addresses.\n" +
			"--print-schema prints the JSON Schema of the document instead.",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			var content []byte
			var err error
			if printSchema {
				content, err = export.Schema(f.document)
			} else {
				var out string
				if out, err = outDir(cmd, args, outFlag); err != nil {
					return err
				}
				content, err = buildExport(out, f)
			}
			if err != nil {
				return err
			}
			if outFile == "" {
				_, err = cmd.OutOrStdout().Write(content)
				return err
			}
			return fsutil.WriteFile(outFile, content, 0o644)
		},
	}
	addExportFlags(cmd, &f, &outFlag, &outFile, &printSchema)
	return cmd
}

// addExportFlags registers the export command's flags, which fill f and the
// output, output file and print-schema variables.
func addExportFlags(cmd *cobra.Command, f *exportFlags, outFlag, outFile *string, printSchema *bool) {
	addOutFlag(cmd, outFlag)
	cmd.Flags().StringVar(&f.document, "schema", export.DocInventory, "document to write: "+strings.Join(export.Documents, ", "))
	cmd.Flags().BoolVar(printSchema, "print-schema", false, "print the JSON Schema of the document --schema names, not the document")
	cmd.Flags().StringVar(outFile, "out-file", "", "file to write the document to (default: standard output)")
	cmd.Flags().StringSliceVar(&f.dropTags, "drop-tag", nil, "tag key to leave out of the inventory; repeat or comma-separate for several")
	cmd.Flags().BoolVar(&f.dropAllTags, "drop-tags", false, "leave all tags out of the inventory")
	cmd.Flags().BoolVar(&f.dropAddresses, "drop-addresses", false, "leave resource addresses and root paths out of the documents that have them, such as the drift summary, the graph, the OCSF inventory and the OCSF findings")
	cmd.Flags().BoolVar(&f.hashIDs, "hash-ids", false, "replace IDs and names in the inventory, and addresses (and, in the OCSF inventory and findings, paths) in the drift summary, the graph, the OCSF inventory and the OCSF findings, with HMAC-SHA256 hashes under a key you hold: from "+export.KeyEnv+", or --hash-key-file; Azure resource IDs are lower-cased before hashing")
	cmd.Flags().StringVar(&f.repoURL, "repo-url", "", "repository the configuration is committed to, for the OCSF inventory and findings, as its web address (default: GITHUB_SERVER_URL/GITHUB_REPOSITORY)")
	cmd.Flags().StringVar(&f.commitSHA, "commit-sha", "", "commit of the repository the configuration is from, 40 or 64 hexadecimal digits, for the OCSF inventory and findings (default: GITHUB_SHA)")
	cmd.Flags().StringVar(&f.configFile, "config", "", "the import's configuration file, whose backend says where each root's state is, for the OCSF inventory and findings")
	cmd.Flags().StringVar(&f.selection, "selection", "", "selection file discover wrote, for the OCSF inventory of --command discover: its reasons say what manages each resource the default rules left out (default: selection.yaml in the output directory, if there is one)")
	cmd.Flags().StringVar(&f.hashKeyFile, "hash-key-file", "", "file with the key --hash-ids hashes with (at least 16 bytes), instead of "+export.KeyEnv)
	cmd.Flags().StringVar(&f.startedAt, "started-at", "", "when the import started, RFC 3339 (such as 2026-11-03T09:30:00Z): the run document's started_at")
	cmd.Flags().StringVar(&f.finishedAt, "finished-at", "", "when the import finished, RFC 3339: the run document's finished_at and the generated_at of the inventory and the drift summary (default for generated_at: when the report was written)")
	cmd.Flags().StringVar(&f.command, "command", "", "command whose run to describe: "+strings.Join(export.Commands, ", ")+" (default: the one whose report the output directory has, import if both; incremental, which has the import's report, and discover and verify, which have none of that kind, must be named)")
	cmd.Flags().StringVar(&f.requestID, "request-id", "", "ID a control plane gave to ask for this run, for the run document's request_id: 1 to 128 letters, digits, and . _ : -")
	cmd.Flags().StringVar(&f.entryPoint, "entry-point", "", "how the run was started, for the run document's attribution: "+strings.Join(export.EntryPoints, ", ")+" (default: mcp if the MCP server started the run, else cli)")
	cmd.Flags().StringVar(&f.mcpClient, "mcp-client", "", "with --entry-point mcp, the name the MCP client gave the server, for the run document's attribution")
	cmd.Flags().BoolVar(&f.mcpElicited, "mcp-elicited", false, "with --entry-point mcp, that the client's user confirmed the run when asked, for the run document's attribution")
}

// buildExport builds the document of the output directory out.
func buildExport(out string, f exportFlags) ([]byte, error) {
	opts := export.Options{
		Out: out, Document: f.document, DropTags: f.dropTags, DropAllTags: f.dropAllTags,
		Command: f.command, RequestID: f.requestID, DropAddresses: f.dropAddresses,
		Attribution: export.Attribution{EntryPoint: f.entryPoint, MCPClient: f.mcpClient, MCPElicited: f.mcpElicited},
	}
	if f.document == export.DocRun {
		opts.Attribution.GitHub = export.GitHubFromEnv(os.Getenv)
	}
	var err error
	if f.document == export.DocOCSFInventory || f.document == export.DocOCSFFindings {
		opts.RepoURL, opts.CommitSHA = repoFromEnv(f.repoURL, f.commitSHA, os.Getenv)
	} else {
		opts.RepoURL, opts.CommitSHA = f.repoURL, f.commitSHA
	}
	if opts.SelectionFile, err = selectionFile(out, f); err != nil {
		return nil, err
	}
	if opts.SelectionFile != "" {
		opts.ScopeOfService = scopeOfService()
	}
	if f.configFile != "" {
		file, err := config.Load(f.configFile, providers.Profiles())
		if err != nil {
			return nil, err
		}
		if file.Backend != nil {
			opts.StateURL = file.Backend.StateURL
		}
	}
	if f.startedAt != "" {
		if opts.StartedAt, err = export.ParseTime("--started-at", f.startedAt); err != nil {
			return nil, err
		}
	}
	if f.finishedAt != "" {
		if opts.FinishedAt, err = export.ParseTime("--finished-at", f.finishedAt); err != nil {
			return nil, err
		}
	}
	switch {
	case f.hashIDs:
		key, err := export.ReadKey(f.hashKeyFile, os.Getenv)
		if err != nil {
			return nil, err
		}
		opts.HashKey = key
	case f.hashKeyFile != "":
		return nil, errors.New("--hash-key-file needs --hash-ids")
	}
	content, err := export.Build(opts)
	if err != nil {
		return nil, fmt.Errorf("export: %w", err)
	}
	return content, nil
}

// selectionFile returns the selection file the OCSF inventory of a discover
// run reads: --selection, which must be there, else selection.yaml in the
// output directory if it has one; "" for none, and for the other documents
// and commands, which have no use for it.
func selectionFile(out string, f exportFlags) (string, error) {
	if f.selection != "" {
		return f.selection, nil
	}
	if f.document != export.DocOCSFInventory || f.command != export.CommandDiscover {
		return "", nil
	}
	path := filepath.Join(out, importer.DefaultSelectionFile)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return path, nil
}

// scopeOfService returns how export finds the scope a provider keeps a
// service's resources in the selection file (see harvest.ProviderWithServiceScope
// and export.Options.ScopeOfService): the provider's own, if it names one,
// else the scope of the inventory.
func scopeOfService() func(provider, service, scope string) string {
	named := map[string]harvest.ProviderWithServiceScope{}
	return func(provider, service, scope string) string {
		p, ok := named[provider]
		if !ok {
			p, _ = providers.New(provider).(harvest.ProviderWithServiceScope)
			named[provider] = p
		}
		if p == nil {
			return scope
		}
		return p.ScopeOfService(service, scope)
	}
}

// repoFromEnv returns the repository URL and the commit the OCSF inventory
// names: the flags' values, else those of the GitHub Actions run, if it
// sets them. The URL of the environment is the server's and the
// repository's together, such as https://github.com/owner/repo. Export
// checks both, whichever way they came.
func repoFromEnv(repoURL, commitSHA string, getenv func(string) string) (string, string) {
	if repoURL == "" {
		if server, repo := strings.TrimRight(getenv("GITHUB_SERVER_URL"), "/"), strings.Trim(getenv("GITHUB_REPOSITORY"), "/"); server != "" && repo != "" {
			repoURL = server + "/" + repo
		}
	}
	if commitSHA == "" {
		commitSHA = getenv("GITHUB_SHA")
	}
	return repoURL, commitSHA
}
