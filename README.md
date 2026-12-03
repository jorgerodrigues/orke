# orke

One install, one SQLite file.

```
go build -o orke ./cmd/orke
./orke issue create -title "Fix login" -description "The form rejects valid passwords."
./orke issue list
./orke issue show 1
```

The file defaults to `orke/orke.db` under the user config directory. `-db` selects another path and goes before the command.

## Issues

- `orke issue create -title T -description D` stores a new issue and prints its id. The title is one line and is trimmed. The description is Markdown, can span lines, and is stored as given. A description that is blank after trimming is rejected. A new issue starts in `Backlog` with no log entries.
- `orke issue list` prints one line per issue, ordered by id. Each line holds the id, status, and title, separated by tabs.
- `orke issue show ID` prints the id, status, title, description, and log. Each log entry is a time, an actor name, and a Markdown body.

A usage error exits 2. That includes no command, an unknown command, a missing or blank field, and an id that is not an integer. A database error or an absent id exits 1.
