package cli

const guideText = "# orke\n" +
	"\n" +
	"## When to use orke\n" +
	"\n" +
	"Use orke for a piece of work that needs a title, a description, a status, and a log. One install keeps one SQLite file. An actor is a display name. People and agents are the same kind of actor. There are no tokens.\n" +
	"\n" +
	"## How to choose and claim\n" +
	"\n" +
	"Run `orke issue list`. Then run `orke issue show ID` for every issue that is not Done or Canceled. Read the title, the description, and the log. Pick the issue that most advances the work. There is no queue. There is no block.\n" +
	"\n" +
	"The issue must be Ready. Claim it by name. Claiming sets In Progress and holds the lease for 15 minutes.\n" +
	"\n" +
	"`orke claim -actor NAME ISSUE` takes the lease. ISSUE is an id, or a title when that title matches one issue. One actor can hold any number of leases.\n" +
	"\n" +
	"`orke renew -actor NAME ISSUE` starts a fresh 15 minutes from now. The actor must hold the lease.\n" +
	"\n" +
	"`orke release -actor NAME ISSUE` clears the lease and returns the issue to Ready. Any actor can release it. When a lease runs out, the issue returns to Ready and the log stays.\n" +
	"\n" +
	"## The log\n" +
	"\n" +
	"Every issue has a log from the moment it is created. Each entry is an actor name, a time, and a Markdown body. The log is the conversation about that work. Any actor can write an entry.\n" +
	"\n" +
	"`orke log -actor NAME -body MARKDOWN ISSUE` appends one entry. The body is stored as given.\n" +
	"\n" +
	"## Done stays Done\n" +
	"\n" +
	"Statuses are Backlog, Ready, In Progress, Done, and Canceled. Any actor can set any status except leaving Done. A follow-up is a new issue. A note on cancel is encouraged.\n" +
	"\n" +
	"`orke status -actor NAME -status STATUS [-note TEXT] ISSUE` sets the status. When the status is Canceled and the note is not blank, the note is a log entry.\n" +
	"\n" +
	"## Commands\n" +
	"\n" +
	"`orke issue create -title T -description D` stores an issue and prints its id. The title is one line and is trimmed. The description is Markdown and is stored as given. A new issue starts in Backlog.\n" +
	"\n" +
	"`orke issue list` prints one line per issue, ordered by id. Each line is the id, the status, and the title, separated by tabs.\n" +
	"\n" +
	"`orke issue show ID` prints the id, the status, the title, the description, and the log. When the issue is in a project, the output includes that project id.\n" +
	"\n" +
	"`orke project create -name NAME [-lead LEAD] [-repo URL]` stores a project and prints its id. The name is required. The lead and the repository URL are optional. The URL is stored and nothing is read from it.\n" +
	"\n" +
	"`orke issue attach -project PROJECT ID` puts the issue in that project. An issue is in at most one project. A later attach moves it.\n" +
	"\n" +
	"`-db path` selects the SQLite file and goes before the command. The default file is `orke/orke.db` under the user config directory.\n" +
	"\n" +
	"A usage error exits 2. A database error or an absent id exits 1.\n"
