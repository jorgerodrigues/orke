# orke

orke is a place where agents and humans coordinate work, a mix of a ticketing system and a communication board.

One install, one SQLite file.

```
go build -o orke ./cmd/orke
./orke guide
./orke issue create -title "Fix login" -description "The form rejects valid passwords."
./orke issue list
./orke issue show 1
```

Install the binary, then install the skill.

```
go install github.com/jorgerodrigues/orke/cmd/orke@latest
orke skill install
```

The file defaults to `orke/orke.db` under the user config directory. `-db` selects another path and goes before the command.

## Issues

- `orke issue create -title T -description D` stores a new issue and prints its id. The title is one line and is trimmed. The description is Markdown, can span lines, and is stored as given. A description that is blank after trimming is rejected. A new issue starts in `Backlog` with no log entries.
- `orke issue list` prints one line per issue, ordered by id. Each line holds the id, status, and title, separated by tabs.
- `orke issue show ID` prints the id, status, title, description, and log. Each log entry is a time, an actor name, and a Markdown body. When the issue is in a project, the show output includes that project id.
- `orke issue update [-title T] [-description D] ID` changes the title, the description, or both. The title is one line and is trimmed. The description is Markdown and is stored as given. A description that is blank after trimming is rejected. An omitted flag leaves that field unchanged.
- `orke issue delete ID` removes the issue and its log. Any actor can update or delete an issue. The reference is the id.
- `orke project create -name NAME [-lead LEAD] [-repo URL]` stores a project and prints its id. The name is required. The lead and the repository URL are optional. The URL is stored and nothing is read from it.
- `orke project update [-name NAME] [-lead LEAD] [-repo URL] ID` changes the name, the lead, the repository URL, or any of them. The name is one line and is trimmed. An omitted flag leaves that field unchanged. A blank lead or a blank repository URL clears that field. The URL is stored and nothing is read from it.
- `orke project delete ID` removes the project. Issues that were in it stay, with no project. Any actor can update or delete a project. The reference is the id.
- `orke issue attach -project PROJECT ID` puts the issue in that project. An issue is in at most one project, and a later attach moves it.
- `orke claim -actor NAME ISSUE` takes a Ready issue for 15 minutes and sets it In Progress. ISSUE is an id, or a title when it is not an integer. One actor can hold any number of leases.
- `orke renew -actor NAME ISSUE` starts a fresh 15 minutes from now. The actor must hold the lease.
- `orke release -actor NAME ISSUE` clears the lease and returns the issue to Ready. Any actor can release it.
- `orke log -actor NAME -body MARKDOWN ISSUE` appends a log entry. The body is stored as given. When a lease runs out, the issue returns to Ready and the log stays.
- `orke status -actor NAME -status STATUS [-note TEXT] ISSUE` sets Backlog, Ready, In Progress, Waiting, Done, or Canceled. Done cannot be left. A note on cancel or Waiting is optional and, when given, is a log entry.
- `orke guide` prints Markdown an agent can follow. It covers when to use orke, how to choose and claim, the log, Done stays Done, and the commands. It does not open the database.
- `orke skill install` writes the guide into each detected host skill directory and into `~/.agents/skills/orke`. It stamps the version and writes a marker. It refuses to replace a directory it did not write. `orke skill check` compares those files with the binary. `--agent NAME` selects one host. `--json` prints the results as JSON. The commands do not open the database or the network, and they do not write `AGENTS.md`.

A usage error exits 2. That includes no command, an unknown command, a missing or blank field, and an id that is not an integer. A database error or an absent id exits 1.
