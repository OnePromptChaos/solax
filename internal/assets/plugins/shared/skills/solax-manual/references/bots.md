# Bots

A bot saves a coding runtime and its settings on one machine. Use a bot when you want the same instructions, model, or session limit for several tasks. To run a coding runtime directly, use `solax chat --project demo --runtime claude`. To use the first ready runtime, omit `--runtime`.

## Manage bots

In Desktop, open **Settings → Bots**. In the CLI, the user can add, list, edit, or remove a bot. A project session can list bots. Only the user can change registrations.

```sh
solax machine list
solax bot add reviewer --machine mac --runtime claude \
  --desc "Reviews Go code and tests" --instructions-file review.md
solax bot list
solax chat --project demo --bot reviewer
solax task send reviewer "Review the login flow" --project demo
solax bot edit reviewer --effort high --max-concurrent 4
solax bot edit reviewer --model "" --effort "" --instructions ""
solax bot rm reviewer
```

Removing a bot keeps its past tasks. A bot can run in an interactive project session or as a child of a session or workflow. Only the interactive session can delegate.

## Select a bot

- Names are case-sensitive Unicode text. Solax trims spaces at both ends and rejects empty names and control characters.
- Active bots on the same machine must have distinct names. Different machines can have bots with the same name. In that case, use the ID from `solax bot list` for chat, task dispatch, edits, and removal.
- Quote names that contain spaces, such as `'Go Reviewer'`. For a name that starts with a dash, put the flags first and use `--` before the name.
- Use `solax recall --bot <bot-id>` to get a summary and related IDs.

## Select a machine and runtime

- `--machine` accepts a name or ID. It defaults to the local machine. If names repeat, use the ID from `solax machine list`.
- `--runtime` is required when you add a bot. Choose `claude`, `codex`, `pi`, `agy`, or a configured Claude Code fork. Check that the machine reports the runtime as ready.
- The project and bot must be on the same machine. To change the machine or runtime, create a new bot.

## Set model and effort

Use `--model` to select a model and `--effort` to set the reasoning effort. Clear either value with an empty string to restore the runtime default. Changes apply to new sessions.

| Runtime | Effort values | Runtime setting |
| --- | --- | --- |
| `claude` and forks | `low`, `medium`, `high`, `xhigh`, `max` | `--effort <level>` |
| `codex` | `minimal`, `low`, `medium`, `high`, `xhigh` | `config.model_reasoning_effort` on thread start or resume and `effort` on `turn/start` |
| `pi` | `off`, `minimal`, `low`, `medium`, `high`, `xhigh` | `--thinking <level>` |
| `agy` | `none`, `low`, `medium`, `high`, `xhigh`, `max` | `--effort <level>` |

## Limit concurrent sessions

Set `--max-concurrent` to a positive integer. The default is 4. Sessions for the same bot share this limit. Direct sessions share a separate limit for each runtime on the machine. When all slots are busy, new tasks stay queued. The daemon can close the longest idle session to free a slot. A later reply resumes that session.

## Set a description, instructions, and options

- Use `--desc` to describe the bot's work and environment. Include the language, platform, and checks that it can run.
- Use `--instructions` or `--instructions-file` to append rules to the Solax role prompt. Choose only one. Use `--instructions-file -` to read from standard input. Changes apply to new sessions.
- Repeat `--option KEY=VALUE` for runtime settings. Solax parses JSON values and treats other values as strings. On edit, the supplied options replace all previous options.
