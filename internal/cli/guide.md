# orke

orke is a place where agents and humans coordinate work, a mix of a ticketing system and a communication board. When a project uses orke, the agent uses it and does not avoid or skip it.

## When to use orke

Use orke for a piece of work that needs a title, a description, a status, and a log. One install keeps one SQLite file. An actor is a display name. People and agents are the same kind of actor. There are no tokens.

## How to choose and claim

Scan the summary first instead of reading every open issue. Run `orke project show ID` (or `orke issue list -project ID -open -json` or `orke issue list -long`) to see statuses, lease holders, lease expiries, and latest log entries. Then run `orke issue show ID` (or `orke issue show -last N ID` when a log is long) only for the issues relevant to your decision. Pick the issue that most advances the work. There is no queue. There is no block.

The issue must be Ready. Claim it by name. Claiming sets In Progress and holds a lease. The default lease is 15 minutes. `-lease` sets a Go duration from 1 minute to 12 hours. A pause longer than a working session is Waiting, not a lease. Leave Waiting alone. Waiting is paused on a person, a review, or an external step, and another agent must not pick it up.

Write the log as the work goes.

`orke claim -actor NAME [-lease DURATION] ISSUE` takes the lease. ISSUE is an id, or a title when that title matches one issue. One actor can hold any number of leases. If the issue is not Ready, claim reports its current status, and when In Progress names the lease holder and expiry.

`orke renew -actor NAME [-lease DURATION] [-json] ISSUE [ISSUE...]` starts the lease from now for one or more issues. The actor must hold each lease. Each issue is checked independently; expired leases report that the issue is Ready and must be claimed again, and leases held by someone else name the current holder. Renew without `-lease` is 15 minutes from now, and that can shorten a longer lease.

`orke release -actor NAME ISSUE` clears the lease and returns the issue to Ready. Any actor can release it. When a lease runs out, the issue returns to Ready and the log stays. Expiry appends one line from the actor orke. Expiry does not set Waiting.

## The log

Every issue has a log from the moment it is created. Each entry is an actor name, a time, and a Markdown body. The log is the conversation about that work. Any actor can write an entry.

`orke log -actor NAME -body MARKDOWN ISSUE` appends one entry and prints a confirmation line stating whether the lease changed. The body is stored as given. `-body -` reads stdin until EOF. `-body-file PATH` reads the file. Passing `-body` and `-body-file` together is a usage error. A missing file is a usage error and names the path. A log by the actor who holds the lease moves the expiry to 15 minutes from now when that is later. A longer lease is left as it is. A log on Ready or In Progress by an actor who does not hold the lease still writes the entry and prints one warning. A log on Waiting, Backlog, or Done writes the entry and prints no warning.

## Done stays Done

Statuses are Backlog, Ready, In Progress, Waiting, Done, and Canceled. Any actor can set any status except leaving Done. A follow-up is a new issue. A note on cancel is encouraged. When the work is paused on a person, a review, or an external step, set Waiting. Setting Waiting clears the lease. Waiting can move to Backlog, Ready, In Progress, or Canceled. When the wait is over, set Ready and claim it.

`orke status -actor NAME -status STATUS [-note TEXT] ISSUE` sets the status. When the status is Canceled or Waiting and the note is not blank, the note is a log entry.

## Commands

Read commands (`issue list`, `issue show`, `project list`, `project show`, and `db`) open the database read-only and never create or modify it. Flags accept either `-flag` or `--flag`. `claim`, `renew`, `release`, `log`, and `status` also work under `orke issue`.

`orke issue create -title T -description D [-project ID] [-status STATUS] [-json]` stores an issue and prints its id. The title is one line and is trimmed. The description is Markdown and is stored as given. `-description -` reads stdin until EOF. `-description-file PATH` reads the file. Passing `-description` and `-description-file` together is a usage error. A missing file is a usage error and names the path. `-project ID` attaches the new issue to an existing project. A new issue starts in Backlog unless `-status` sets another status. `-json` prints one JSON object.

`orke issue list [-long] [-project ID] [-status STATUS] [-open] [-json]` prints one line per issue, ordered by id. By default each line is the id, the status, and the title, separated by tabs. `-long` adds lease actor, lease expiry, and log count. `-project` filters to one project, `-status` filters to one effective status, and `-open` excludes Done and Canceled. `-json` prints one JSON array with each issue's project, lease, log count, and complete latest log entry.

`orke issue show [-last N] [-json] ID` prints the id, the status, the title, the description, and the log. When the issue is in a project, the output includes that project id. `-last N` shows only the last N complete log entries. `-json` prints one JSON object.

`orke issue update [-title T] [-description D] ID` changes the title, the description, or both. The title is one line and is trimmed. The description is stored as given. A description that is blank after trimming is rejected. `-description -` reads stdin until EOF. `-description-file PATH` reads the file. Passing `-description` and `-description-file` together is a usage error. A missing file is a usage error and names the path.

`orke issue delete ID` removes the issue and its log. Any actor can update or delete an issue. The reference is the id.

`orke project create -name NAME [-lead LEAD] [-repo URL] [-json]` stores a project and prints its id. The name is required. The lead and the repository URL are optional. The URL is stored and nothing is read from it. `-json` prints one JSON object.

`orke project list [-json]` prints one line per project, ordered by id, with no header. Each line holds the id and the name, separated by a tab. The lead and the repository URL are not on this list. `-json` prints one JSON array.

`orke project show [-json] ID` prints the name, the lead, the repository URL, issue counts by status, and one summary line per issue with its lease holder, expiry, and latest log preview. A missing lead or repository URL still prints its line. `-json` prints one JSON object including each issue's complete latest log entry.

`orke project update [-name NAME] [-lead LEAD] [-repo URL] ID` changes the name, the lead, the repository URL, or any of them. The name is one line and is trimmed. An omitted flag leaves that field unchanged. A blank lead or a blank repository URL clears that field. The URL is stored and nothing is read from it.

`orke project delete ID` removes the project. Issues that were in it stay, with no project. Any actor can update or delete a project. The reference is the id.

`orke issue attach -project PROJECT ID` puts the issue in that project. An issue is in at most one project. A later attach moves it.

`orke db [-json]` prints the selected database path, its source, whether it exists, whether it is readable and writable, and its schema version without opening it for writing.

`orke version` (or `orke -version`) prints the installed version and source revision without opening the database.

`orke skill install` writes this guide into each detected host skill directory and into `~/.agents/skills/orke`. A host is Claude, Cursor, Codex, or Copilot, and it is detected when its home directory exists. The command stamps the version and writes a marker. It refuses to replace a directory it did not write. `orke skill check` compares the installed files with this binary. `-agent NAME` selects one host. The shared directory is still written. `-json` prints one JSON array.

`-db path` selects the SQLite file. It can come before the command or after it. When `-db` is omitted and `ORKE_DB` is set and not empty, that path is the file. The default file is `orke/orke.db` under the user config directory.

A usage error exits 2. A database error or an absent id exits 1.
