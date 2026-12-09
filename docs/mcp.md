# Using the SoftPractice MCP server

English | [Русский](mcp_ru.md)

MCP is optional: coding agents with terminal access can work directly through
the CLI and the starter project's root `AGENTS.md` (see
[Working with an AI agent](../README.md#working-with-an-ai-agent)). Use MCP
primarily for clients without terminal access or when you want built-in MCP
confirmations for `submit` and `update`.

Connect any stdio MCP client using the
[README instructions](../README.md#mcp-server) (`command`: `softpractice`,
`args`: `["mcp"]`, or the built-in `softpractice mcp setup` shortcuts for
`claude-desktop` / `codex-desktop`; the older `["mcp", "connect"]` remains a
compatible alias). On macOS, Linux, and Windows, the client starts and stops
`softpractice mcp` automatically over stdio. It initializes and lists tools even
before any project is downloaded — no separate server, open terminal, or
post-reboot reconfiguration is required.

For the built-in desktop shortcuts (`softpractice mcp setup` / `remove`):
Claude Desktop uses `claude_desktop_config.json` (including the Microsoft Store
path on Windows); Codex uses `~/.codex/config.toml` (or `$CODEX_HOME/config.toml`)
with a 180-second tool timeout shared across Codex Desktop, CLI, and the IDE
extension. `mcp setup` supports `--print` to inspect the generated JSON/TOML
without writing; both `setup` and `remove` preserve other settings and save the
previous file as `.bak`, and repeated `remove` calls are safe.

Project selection happens per tool call:
1. If started with `--project DIR`, the server is strictly pinned to that folder
   and rejects attempts to target another project (`project_pinned`).
2. Otherwise, every lesson tool accepts an optional `project` argument — a
   relative or absolute folder path, or a `project_id`. This fits opening a
   single parent workspace folder containing several downloaded practicums.
3. When `project` is omitted, the server checks the current working directory,
   then its immediate subfolders (by `.softpractice/project.json`), then the
   user-level registry of projects saved by CLI commands (`starter`,
   `project restore`, `status`, `submit`, `update`) next to `config.json`. One
   match is selected automatically; multiple matches return `project_ambiguous`
   with the list of candidate paths.

Every selected directory is still verified via Git, `.softpractice/project.json`,
and workspace ownership on the SoftPractice server. `submit` and `update`
confirmations always display the exact project folder path.

### Upgrading from v0.2.x

- The separate local lesson server and `softpractice mcp status` have been
  removed; stop any old terminal running `softpractice mcp`.
- Existing client configs using `args: ["mcp", "connect"]` continue to work as a
  compatible alias, or you can re-run `softpractice mcp setup <client>` to
  update them to `["mcp"]`.
- Projects downloaded with v0.2.x are not yet in `projects.json`: if you use
  Claude Desktop, run `softpractice status` once inside an existing project
  folder (or paste its path in chat) so Desktop can discover it.

## What to ask the agent

Write your request in the chat with your MCP client (for example, Claude
Desktop, Codex, or another MCP-compatible client). The agent translates it into
tool calls; the server accepts structured calls, not free-form text or shell
commands. You do not need to memorize the tool names. Mention “SoftPractice MCP”
when the agent has several sources of information.

| Example request | Tool |
| --- | --- |
| “Use SoftPractice MCP to list my available lesson projects.” | `projects` |
| “Use SoftPractice MCP to show my lesson status and what I should do next.” | `status` |
| “We are working on the project in clickhouse-analytics — show status and task.” | `status`, `task` with `project` |
| “Show the current assignment and its requirements.” | `task` |
| “Show the theory material for this lesson.” | `material` |
| “Show the material for pa-foundation-01.” | `material` with `lesson_id` |
| “Show the prepared hints I have already opened.” | `hints` |
| “Run the lesson's public checks on my current files.” | `check` |
| “Submit my committed solution for review and wait up to 45 seconds.” | `submit` with `wait_seconds` |
| “Show the latest evaluation result.” | `result` |
| “Wait up to 45 seconds for the evaluation.” | `result` with `wait_seconds` |
| “Show my recent submissions for this lesson.” | `submissions` |
| “Apply the pending lesson update after showing me the file changes.” | `update` |

For example, start with:

> Use SoftPractice MCP to read my status, task, and material. Explain the
> requirements and help me plan my work. Let me write the solution myself.

The wording is flexible. `status` returns `next_actions` with a tool and its
arguments, a Git command, or a page URL. Ask the agent to follow those actions;
some steps need your input on the website.

## Supported tools and parameters

All parameters are optional. Tools without parameters receive `{}`. Every lesson
tool (other than `projects`) also accepts an optional `"project"` argument (a
relative or absolute lesson folder path, or its `project_id`). The JSON examples
below are tool arguments, not text to paste into a terminal.

| Tool | Arguments | Result and conditions |
| --- | --- | --- |
| `projects` | `{"directory":"/path/to/work"}` or `{}` | Lists linked lesson projects (`path`, `project_id`, `workspace_id`, `assignment_id`, `assignment_version`, `source`). Without `directory`, scans the current directory, its immediate subfolders, and the CLI's saved list; with `directory`, scans only that folder and its immediate subfolders; with `--project DIR`, returns only the pinned project. Local only (no network). |
| `status` | `{"project":"my-lesson"}` or `{}` | Account, linked lesson and version, `project_path`, Git HEAD, clean/dirty tree, latest submission, and `next_actions`. Read it first and after each step. |
| `task` | `{"project":"my-lesson"}` or `{}` | The assignment pinned to the lesson version in the selected folder; also indicates a pending transition or version update. |
| `material` | `{"lesson_id":"pa-foundation-01"}`, `{"project":"my-lesson"}`, or `{}` | Theory for the specified lesson, or the selected folder's lesson by default. `material` is `null` if no theory is available. |
| `hints` | `{"project":"my-lesson"}` or `{}` | Only the hints already opened. `status` is `available`, `exhausted`, or `unavailable`; `url` points to the assignment page. |
| `check` | `{"project":"my-lesson"}` or `{}` | Runs published public checks on the working tree, including uncommitted changes. Returns `passed`, output, and a failure description when applicable. |
| `submit` | `{"project":"my-lesson","wait_seconds":45}` or `{}` | Sends committed HEAD after your confirmation (showing folder, lesson, and commit). Requires a clean tree and a submittable lesson. Does not run local checks. Returns submission IDs and the result URL; with a wait, also the evaluation or a waiting error. |
| `result` | `{"submission_id":"<canonical UUID>","wait_seconds":45}` or `{"project":"my-lesson"}` | Reads a specified submission, or the latest by default. Returns `ready`, `pending`, or `superseded`. Immediately after a transition, the latest result may belong to the previous lesson (`previous_lesson_id`). |
| `submissions` | `{"project":"my-lesson"}` or `{}` | Up to five recent submissions of the lesson, newest first. |
| `update` | `{"project":"my-lesson"}` or `{}` | Applies a pending transition, lesson version update, or missing public checks configuration. Requires a clean tree; shows the folder and file operations for your confirmation and commits the update to Git. |

`wait_seconds` is an integer from **0 to 600**. Omitting it or using `0` returns
without waiting for the evaluation. Use a value below your client's tool
timeout; **45 seconds** is the server's suggested wait. If the outcome is
`pending`, call `result` again, respecting `next_poll_seconds` when provided.
`ready` means the evaluation finished; inspect the result to see whether the
solution was accepted, needs revision, or encountered a technical failure.
`superseded` means this evaluation will have no result; submit a new commit.

`check` keeps the last 32 KiB of combined stdout/stderr. When output was cut,
`truncated` is `true`. Failed checks return `passed: false`; inability to run
the tool, such as missing authorization, is a tool error.

The assignment and theory are also available as Markdown resources:

- `softpractice://lesson/task`
- `softpractice://lesson/material`

Resource access depends on the client. Static resources have no parameters and
work when a single project resolves automatically (or via `--project`). With
multiple projects, use the `task` and `material` tools with `project`.

## A lesson session

1. Read `status`, then `task` and `material`. Optionally read opened `hints`.
2. Work on your solution. Editing files and making Git commits are separate
   editor or shell actions; the MCP server has no tools for them.
3. Run `check`. It sees your uncommitted work. When ready, commit all changes.
4. Call `submit` and review the confirmation showing the lesson and commit.
   You must confirm in the client's confirmation UI; saying “yes” in the chat
   does not replace that confirmation.
5. Read `result`, or wait for it with `wait_seconds`. If waiting after a
   submission fails, the submission may already have been sent: use its ID
   with `result` instead of immediately submitting again.
6. Read the feedback. Answer reviewer questions yourself on `result_url` when
   `questions_answerable` is true. After acceptance, read `status` and apply
   `update` when offered. Review its file list before confirming.

## What remains outside MCP

The server does not expose `login`, `logout`, `starter`, `project restore`,
`set`, or `open`. Ask for these and the agent may suggest a terminal command
or use its separate shell/browser tools; they are not SoftPractice MCP calls.

Open the next hint on the assignment page yourself. The MCP server cannot
open hints, return the reviewer's directions (`--directions`), or return the
text of reviewer questions. It provides findings and the number of questions;
read and answer the questions on the result page. The server instructions
also tell the agent not to obtain those texts through the CLI or answer the
questions for you. These boundaries guide the agent; they do not disable its
separate shell tools.

## When something does not work

| Symptom or code | What to do |
| --- | --- |
| `project_not_found` | Download a project with `softpractice starter` (or restore with `softpractice project restore`), or pass the project folder path in the `project` argument. |
| `project_ambiguous` | Multiple lesson projects were found. Pick the target path from the `projects` field and pass it in the `project` argument (or tell the agent which folder to use). |
| `project_pinned` | The server was started with `--project DIR` and is pinned to one folder. Remove `--project` from your MCP client config to work with multiple projects. |
| Server does not start | Check that the client can find the installed CLI; use its executable's full path if needed. If `--project` is used, verify that the folder exists. |
| `not_git_repository` or `project_not_linked` | Point to a linked lesson Git project (containing `.softpractice/project.json`), not an unrelated folder. Download or restore the project with the CLI if needed. |
| `login_required` | Run `softpractice login` in a terminal on the same computer and retry the tool. |
| `checks_not_published` | Compare `.softpractice/checks.json` with the lesson's published checks. Apply an offered update, or inspect the commands and run `softpractice check` in a terminal. |
| `confirmation_unavailable` | The client cannot ask for confirmation through MCP elicitation. Run `softpractice submit` or `softpractice update` yourself in a terminal. |
| `declined` | You declined or dismissed the confirmation; nothing was sent or applied. Call the tool again when ready. |
| `changed_since_confirmation` | The project or lesson changed while you were confirming. Read `status` and call the tool again to review a new confirmation. |
| Tool timed out | Reduce `wait_seconds` or increase the client's tool timeout. Check `status` or `result` before retrying `submit`. |

Tool errors carry `isError` and a JSON error with `code`, `message`, and,
when applicable, `action` and `projects` (for `project_ambiguous`). API errors
can also include `http_status`, `api_code`, and `support_id`. Keep the support
ID when reporting a problem.
