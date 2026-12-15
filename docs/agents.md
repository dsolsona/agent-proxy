# Use agent-proxy with Codex or Claude Code

[Operator guide](README.md) · [Read the skill](../skills/agent-proxy/SKILL.md)

The optional skill teaches an agent to use an **already provisioned client**.
It contains no credentials. Installing it does not start a gateway, register
an MCP server, enforce isolation or grant permission to perform actions.

## Install on the client

From a checkout, copy the same directory into the chosen client's personal
skills directory. Run only the block you need. If the destination already
exists, inspect it before updating. The commands refuse to overwrite it.

### [Codex](https://developers.openai.com/codex/skills/)

```sh
mkdir -p "$HOME/.agents/skills"
test ! -e "$HOME/.agents/skills/agent-proxy" &&
  cp -R skills/agent-proxy "$HOME/.agents/skills/"
```

### [Claude Code](https://code.claude.com/docs/en/skills)

```sh
mkdir -p "$HOME/.claude/skills"
test ! -e "$HOME/.claude/skills/agent-proxy" &&
  cp -R skills/agent-proxy "$HOME/.claude/skills/"
```

Start a fresh session in the client environment. Use `$agent-proxy` in
Codex or `/agent-proxy` in Claude Code. For example, after the operator
provisions the [PostgreSQL client](postgresql.md#open-query-and-close), try

> Use agent-proxy to list open database listeners. Don't open or close any.

The expected command is `ap connections`. Empty output can mean no active
listeners. If the agent asks for an upstream password, stop and check the
client setup. Keep credentials out of prompts and skill files.

## What to provide

Give the agent the assigned resource name, permitted operation and public
configuration details. For a client that needs `ap`, install `bin/ap` on
the client PATH. Deliver local secrets separately with restricted permissions.
Follow the [mode table](README.md#configure-the-listener) for each client.
A VM must receive its own copy of the skill and a working route to the
gateway. Host installation alone does not provision a guest.
