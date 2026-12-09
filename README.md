<p align="center">
  <a href="https://softpractice.ru">
    <img src="https://raw.githubusercontent.com/arthur-s/softpractice-cli/main/docs/assets/softpractice-logo-horizontal-navy.png" alt="SoftPractice" width="360">
  </a>
</p>

# SoftPractice CLI

English | [Русский](https://github.com/arthur-s/softpractice-cli/blob/main/README_RU.md)

The command-line companion for [SoftPractice](https://softpractice.ru) — an
online platform for project-based programming practice with an AI mentor.

SoftPractice lets you work on realistic programming tasks in local Git
projects, submit committed solutions for review, receive feedback, and continue
through a practicum lesson by lesson. The CLI connects your local development
workflow to your SoftPractice workspace.

## Install

```bash
npm install -g @softpractice/softpractice-cli
```

Verify the installation:

```bash
softpractice --help
```

## Getting started

Sign in to SoftPractice:

```bash
softpractice login
```

Download the starter project for your current practicum:

```bash
softpractice starter
```

Open the created directory, check the project state, and read the assignment:

```bash
cd <project-directory>
softpractice status
softpractice task
softpractice material
```

Work on the project and commit your changes with Git. When the solution is
ready, submit the current commit and wait for the result:

```bash
softpractice submit --wait
```

Read the result again at any time, or open it in the browser:

```bash
softpractice result
softpractice open result
```

After an accepted solution, apply the transition to the next available lesson:

```bash
softpractice update
```

`softpractice status` always ends with the next step.

## Common commands

| Command | Description |
| --- | --- |
| `softpractice login` | Sign in through the browser |
| `softpractice starter` | Download the first lesson project |
| `softpractice status` | Show the project state and the next step |
| `softpractice task` | Show the assignment |
| `softpractice material` | Show the theory material; `--lesson ID` for another lesson |
| `softpractice hint` | Show the hints you have opened; the next one is opened on the assignment page |
| `softpractice check` | Run public checks against the current working tree |
| `softpractice submit` | Submit the current committed Git revision; `--wait` waits for the result |
| `softpractice result` | Show the evaluation result; `--wait` waits for it, `--directions` adds the reviewer's recommendations |
| `softpractice submissions` | Show the recent submissions of the lesson |
| `softpractice update` | Apply the transition to the next lesson, or move to a newer version of the current lesson (replaces only lesson files, never yours; optional until the lesson ends) |
| `softpractice open` | Open the task, material, or latest result in the browser |
| `softpractice mcp` | Optional local stdio MCP server (started automatically by MCP clients) |
| `softpractice mcp setup` | Built-in MCP setup shortcut for `claude-desktop` or `codex-desktop` |
| `softpractice mcp remove` | Remove the MCP entry from `claude-desktop` or `codex-desktop` settings |
| `softpractice project restore` | Restore a project from the latest usable revision |

Run `softpractice help <command>` for detailed help.

## Local checks

Run the public checks while working, including against uncommitted changes:

```bash
softpractice check
```

The command uses the current working tree and does not submit anything. If the
project uses a Python virtual environment, activate it first so the configured
`python3` command resolves to that environment.

To run the checks automatically against the exact committed revision before
each submission:

```bash
softpractice set auto-checks true
```

`softpractice submit --checks` enables the same pre-submission check for one
run. Unlike `softpractice check`, submission checks require a clean working
tree and run in an isolated snapshot of `HEAD`.


Lessons can declare historical data needed by their checks. The CLI downloads
and validates those inputs from your own workspace before starting the checks;
these runs require a network connection. Historical inputs are temporary and
never enter your project or submission. If the workspace advances during the
check, update the project and retry.

## Reviewer questions

When the reviewer asks questions about your solution, `softpractice result`
and `softpractice status` say so and give the link to the result page, where
you answer them.

## Machine-readable output

`status`, `task`, `material`, `hint`, `result`, `submissions`, and `submit`
accept `--json`. Each document has a `kind`; on an error the command prints a
`softpractice.error` document, also for an invalid command line (code
`usage`) and for a declined `submit` confirmation (code `declined`).

```bash
softpractice result --wait --timeout 10m --json
```

Exit codes: `0` done, `1` error, `2` invalid arguments, `3` the evaluation is
not ready yet, `4` the evaluation was superseded and will have no result.

## Working with an AI agent

The primary way to use SoftPractice with any coding agent that has terminal
access (Claude Code, Codex, Cursor, OpenCode, Antigravity, DeepSeek harness,
and others) is directly through the CLI and the starter project's root
`AGENTS.md` / `CLAUDE.md` — no MCP setup is required.

- **Direct CLI workflow:** the agent reads and drives the lesson through
  standard commands (`status`, `task`, `material`, `hint`, `check`, `submit`,
  `result`, `update`), using `--json` on supported commands (see
  [Machine-readable output](#machine-readable-output)).
- **Built-in project rules:** every starter project already includes `AGENTS.md`
  and `CLAUDE.md` (`CLAUDE.md` imports `@AGENTS.md`) in its root folder, so
  coding agents pick up the project workflow and learning boundaries
  automatically. Both files are tracked in Git, `softpractice update` never
  replaces them, and they are excluded from your submissions.
- **What stays with you:** opening new hints on the assignment page, answering
  reviewer questions on the result page, and deciding when to commit, submit,
  or apply updates.

### Quickstart prompt

Copy this prompt into your coding agent to install the CLI, sign in, download
your starter project, and inspect the first task before writing any code:

```text
Set up SoftPractice CLI and prepare my lesson project:
1. Install the CLI with `npm install -g @softpractice/softpractice-cli`. If npm is unavailable, install it with Go using the latest release version (`go install -ldflags "-X main.cliVersion=<release-version>" github.com/arthur-s/softpractice-cli/cmd/softpractice@latest`) so `softpractice version` reports a semantic version (not `dev`). Verify with `softpractice --help` and `softpractice version`.
2. Run `softpractice login`, show me the verification URL and code, and wait until I confirm sign-in in the browser.
3. Run `softpractice starter` to download the starter project. If no practicum has been started yet, tell me to open https://softpractice.ru/learning, start a practicum, and then retry `softpractice starter`.
4. Change into the created project directory, read the root `AGENTS.md`, and run `softpractice status` and `softpractice task`.
5. Briefly summarize the task requirements and stop. Do not write the solution, make a Git commit, or run `softpractice submit` until we discuss the plan.
```

## MCP server

MCP is an **optional** integration. If your coding agent already has terminal
access, working directly through the CLI and `AGENTS.md` (see
[Working with an AI agent](#working-with-an-ai-agent)) is simpler and needs no
extra setup.

Use `softpractice mcp` primarily when:

- your client has **no terminal access** (for example, Claude Desktop); or
- you want **built-in MCP confirmation dialogs** (MCP elicitation) for `submit`
  and `update`.

### 1. Connect your client

Install the CLI first (see [Install](#install)). No lesson project is needed for
this step. You do not need to start a separate server or keep a terminal open —
the client spawns and stops `softpractice mcp` over stdio automatically
(including after a reboot). Choose the option that fits your client:

**Option A — Prompt your agent (easiest for any coding agent):**

```text
Register a stdio MCP server named `softpractice` in your MCP configuration:
- command: `softpractice` (or the full path from `which softpractice` / `where softpractice` if the client does not inherit the shell PATH)
- args: `["mcp"]`
Keep all other settings intact and let me know if I need to restart the client.
```

**Option B — Desktop shortcut (Claude Desktop / Codex Desktop):**

For Claude Desktop, open the app once before running setup. After setup, quit
the desktop app completely and start it again:

```bash
softpractice mcp setup claude-desktop
# or
softpractice mcp setup codex-desktop
```

`mcp setup` registers the CLI's native executable path and `["mcp"]` (supports
`--print` to inspect the generated JSON/TOML without writing).

To remove the entry later:

```bash
softpractice mcp remove claude-desktop
# or
softpractice mcp remove codex-desktop
```

Both `mcp setup` and `mcp remove` preserve other settings and back up the
previous file as `.bak` (see `softpractice help mcp` or the
[MCP usage guide](https://github.com/arthur-s/softpractice-cli/blob/main/docs/mcp.md)
for details).

**Option C — Manual setup (universal stdio contract):**

Any MCP-compatible client connects using the same stdio contract (`command`:
`softpractice` or its full executable path, `args`: `["mcp"]`; if your client
lets you configure a tool timeout, at least `180` seconds is recommended):

```json
{
  "mcpServers": {
    "softpractice": {
      "command": "softpractice",
      "args": ["mcp"]
    }
  }
}
```

**Upgrading from v0.2.x:** the separate local lesson server and
`softpractice mcp status` are no longer needed — stop any old terminal running
`softpractice mcp`. Existing `args: ["mcp", "connect"]` configs keep working as
a compatible alias (or re-run `softpractice mcp setup <client>` to update to
`["mcp"]`). For Desktop clients, run `softpractice status` once inside an
existing v0.2.x project folder (or mention its path in chat) to register it.

### 2. How MCP selects a lesson project

Sign in (`softpractice login`) and download a project (`softpractice starter`)
or restore one (`softpractice project restore`). No extra files are needed
inside lesson projects — the CLI relies on the existing
`.softpractice/project.json`.

- **One shared workspace folder:** you can open a single parent folder (for
  example `~/softpractice-work/`) in your coding harness and download lesson
  projects into it. When one linked project is inside, MCP picks it
  automatically; when several exist, mention the folder name or `project_id` in
  chat and the agent passes it in the optional `project` tool argument (or
  inspects available projects with `projects`).
- **Opening a lesson folder directly:** when the client starts inside a linked
  lesson folder, every tool works without passing `project`. Multiple practicum
  windows can run in parallel without conflict.
- **Desktop clients (Claude Desktop, global Codex Desktop):** CLI project
  commands (`starter`, `project restore`, `status`, `submit`, `update`)
  automatically record the project path in a user-level registry next to
  `config.json`, so Desktop clients find projects even after a reboot. You can
  also give the agent a folder path directly in chat.
- **Strict pinning (optional):** passing `--project DIR` to `softpractice mcp`
  pins the server to that single folder and blocks switching via the `project`
  tool parameter.

The server initializes and lists tools cleanly even in an empty folder before
any project is downloaded, avoiding startup connection errors in MCP clients.

### 3. Using the server

The server exposes ten tools. Ask the agent in ordinary language; it chooses
the tool and passes structured arguments. These are MCP tool names, not slash
commands. See the
[MCP usage guide](https://github.com/arthur-s/softpractice-cli/blob/main/docs/mcp.md)
for example requests, exact parameters, the lesson workflow, and
troubleshooting.

| Tool | What it does |
| --- | --- |
| `projects` | List discovered lesson projects (current directory, immediate subfolders, and CLI-saved projects) |
| `status` | Project state, `project_path`, and `next_actions`, each naming the tool to call next or a page for you |
| `task` | The assignment of the selected lesson project |
| `material` | The theory material; `lesson_id` for another lesson |
| `hints` | The hints you have already opened |
| `check` | Run the public checks on the working tree |
| `submit` | Submit the committed `HEAD`, after you confirm; `wait_seconds` waits for the result |
| `result` | The evaluation result; `wait_seconds` waits for it |
| `submissions` | The recent submissions of the lesson |
| `update` | Apply the lesson update, after you confirm the list of files it changes |

The task and the material are also available as the resources
`softpractice://lesson/task` and `softpractice://lesson/material` when a single
project resolves automatically (or via `--project`). With multiple projects, use
the `task` and `material` tools with `project`.

What the server leaves to you:

- `submit` and `update` ask you to confirm in the client, with the commit or
  the list of files. If the client cannot ask (it does not support MCP
  elicitation), they do nothing and return `confirmation_unavailable`; run
  `softpractice submit` or `softpractice update` in a terminal instead.
- Results never include the reviewer's recommendations (`--directions`) or
  the text of the reviewer's questions. You answer the questions on the result
  page; the agent gets their number and the link.
- The agent sees only the hints you have opened; you open the next one on the
  assignment page.
- `check` runs only the checks the server publishes for the lesson. If
  `.softpractice/checks.json` differs, it returns `checks_not_published`:
  review the commands and run `softpractice check` in a terminal.
- `login`, `logout`, `starter`, `project restore`, `set`, and `open` are not
  available through MCP.

These limits apply to the MCP tools. An agent that can run shell commands can
also run the `softpractice` commands themselves.

Errors are tool results with `isError` and a JSON body
`{"error": {"code", "message", "action"}}`; `action` says what you have to do,
for example `login_required` asks you to run `softpractice login`.

Tool names and descriptions are in English, for the model. Messages meant for
you, such as the confirmation and error messages, use the CLI language (see
below); when no language or `ru`/`en` system locale is set, the MCP server uses
Russian, the language of the practicum. To change it, run
`softpractice set lang en` (picked up without restarting the client), set
`SOFTPRACTICE_LANGUAGE` in the server's `env` in the client configuration, or
pass `--lang en` before `mcp`.

## Language

SoftPractice CLI supports English and Russian and selects a language from the
system locale when possible.

Choose a language explicitly:

```bash
softpractice set lang en
softpractice set lang ru
```

You can also override it for a single command:

```bash
softpractice --lang ru status
```

## Project recovery

If the original project directory is unavailable, restore the latest usable
revision into a new directory:

```bash
softpractice project restore \
  --practicum <practicum-id> \
  --directory ./restored-project
```

The CLI never overwrites an existing project directory.

## Links

- [SoftPractice](https://softpractice.ru)
- [Source code](https://github.com/arthur-s/softpractice-cli)
- [Issues](https://github.com/arthur-s/softpractice-cli/issues)

## License

[MIT](LICENSE)
