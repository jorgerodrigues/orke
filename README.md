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

The file defaults to `orke/orke.db` under the user config directory. When `ORKE_DB` is set and not empty, that path is the file. `-db` overrides `ORKE_DB` and can come before the command or after it. Read commands (`issue list`, `issue show`, `project list`, `project show`, and `db`) open the database read-only and never create or modify it.

## Issues

- `orke issue create -title T -description D [-project ID] [-status STATUS] [-json]` stores a new issue and prints its id. The title is one line and is trimmed. The description is Markdown, can span lines, and is stored as given. A description that is blank after trimming is rejected. `-description -` reads stdin until EOF. `-description-file PATH` reads the file. Passing `-description` and `-description-file` together is a usage error. A missing file is a usage error and names the path. `-project ID` attaches the issue to an existing project on create. A new issue starts in `Backlog` unless `-status` sets another status, with no log entries. `-json` prints one JSON object.
- `orke issue list [-long] [-project ID] [-status STATUS] [-open] [-json]` prints one line per issue, ordered by id. By default each line holds the id, status, and title, separated by tabs. `-long` adds lease actor, lease expiry, and log count. `-project` filters to one project, `-status` filters to one effective status, and `-open` excludes Done and Canceled. `-json` prints one JSON array with each issue's project, lease, log count, and complete latest log entry.
- `orke issue show [-last N] [-json] ID` prints the id, status, title, description, and log. Each log entry is a time, an actor name, and a Markdown body. When the issue is in a project, the show output includes that project id. `-last N` limits the output to the last N complete log entries. `-json` prints one JSON object.
- `orke issue update [-title T] [-description D] ID` changes the title, the description, or both. The title is one line and is trimmed. The description is Markdown and is stored as given. A description that is blank after trimming is rejected. `-description -` reads stdin until EOF. `-description-file PATH` reads the file. Passing `-description` and `-description-file` together is a usage error. A missing file is a usage error and names the path. Omitting `-title` leaves the title unchanged. Omitting `-description` and `-description-file` leaves the description unchanged.
- `orke issue delete ID` removes the issue and its log. Any actor can update or delete an issue. The reference is the id.
- `orke project create -name NAME [-lead LEAD] [-repo URL] [-json]` stores a project and prints its id. The name is required. The lead and the repository URL are optional. The URL is stored and nothing is read from it. `-json` prints one JSON object.
- `orke project list [-json]` prints one line per project, ordered by id, with no header. Each line holds the id and the name, separated by a tab. The lead and the repository URL are not on this list. `-json` prints one JSON array.
- `orke project show [-json] ID` prints the name, the lead, the repository URL, issue counts by status, and one summary line per issue with its lease holder, expiry, and latest log preview. A missing lead or repository URL still prints its line. `-json` prints one JSON object including each issue's complete latest log entry.
- `orke project update [-name NAME] [-lead LEAD] [-repo URL] ID` changes the name, the lead, the repository URL, or any of them. The name is one line and is trimmed. An omitted flag leaves that field unchanged. A blank lead or a blank repository URL clears that field. The URL is stored and nothing is read from it.
- `orke project delete ID` removes the project. Issues that were in it stay, with no project. Any actor can update or delete a project. The reference is the id.
- `orke issue attach -project PROJECT ID` puts the issue in that project. An issue is in at most one project, and a later attach moves it.
- `orke claim -actor NAME [-lease DURATION] ISSUE` takes a Ready issue and sets it In Progress. The default lease is 15 minutes. `-lease` sets a Go duration from 1 minute to 12 hours. ISSUE is an id, or a title when it is not an integer. One actor can hold any number of leases. If the issue is not Ready, claim reports its current status, and when In Progress names the lease holder and expiry.
- `orke renew -actor NAME [-lease DURATION] [-json] ISSUE [ISSUE...]` starts the lease from now for one or more issues. The actor must hold each lease. Each issue is checked independently; expired leases report that the issue is Ready and must be claimed again, and leases held by someone else name the current holder. Renew without `-lease` is 15 minutes from now, and that can shorten a longer lease.
- `orke release -actor NAME ISSUE` clears the lease and returns the issue to Ready. Any actor can release it. When a lease runs out, the issue returns to Ready and the log stays. Expiry appends one line from the actor orke. Expiry does not set Waiting.
- `orke log -actor NAME -body MARKDOWN ISSUE` appends a log entry and prints a confirmation line stating whether the lease changed. The body is stored as given. `-body -` reads stdin until EOF. `-body-file PATH` reads the file. Passing `-body` and `-body-file` together is a usage error. A missing file is a usage error and names the path. A log by the actor who holds the lease moves the expiry to 15 minutes from now when that is later. A longer lease is left as it is. A log on Ready or In Progress by an actor who does not hold the lease still writes the entry and prints one warning. A log on Waiting, Backlog, or Done writes the entry and prints no warning.
- `orke status -actor NAME -status STATUS [-note TEXT] ISSUE` sets Backlog, Ready, In Progress, Waiting, Done, or Canceled. Done cannot be left. A note on cancel or Waiting is optional and, when given, is a log entry.
- `orke db [-json]` prints the selected database path, its source, whether it exists, whether it is readable and writable, and its schema version without opening it for writing.
- `orke version` (or `orke -version`) prints the installed version and source revision without opening the database.
- `orke guide` prints Markdown an agent can follow. It covers when to use orke, how to choose and claim, the log, Done stays Done, and the commands. It does not open the database.
- `orke skill install` writes the guide into each detected host skill directory and into `~/.agents/skills/orke`. It stamps the version and writes a marker. It refuses to replace a directory it did not write. `orke skill check` compares those files with the binary. `-agent NAME` selects one host. `-json` prints the results as JSON. The commands do not open the database or the network, and they do not write `AGENTS.md`.

Flags accept either `-flag` or `--flag`. `claim`, `renew`, `release`, `log`, and `status` also work under `orke issue`.

A usage error exits 2. That includes no command, an unknown command, a missing or blank field, and an id that is not an integer. A database error or an absent id exits 1.
