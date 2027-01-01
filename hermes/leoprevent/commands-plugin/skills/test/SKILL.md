---
description: Watch LeoPrevent catch and fix a planted vulnerability, end to end
---
Use the terminal tool for shell commands. The installed LeoPrevent binary is `"${HERMES_HOME:-$HOME/.hermes}/leoprevent/bin/leoprevent-plugin"`. Use that path whenever the instructions below call leoprevent-plugin. `$ARGUMENTS` means the user's instruction alongside this skill invocation, not a shell environment variable.

Create the scratch file with write_file and repair it with patch. Hermes does not run the review hook for terminal-only edits.

Run a safe end to end check of LeoPrevent on this machine. You will write one small
scratch file containing a single deliberate flaw, let LeoPrevent flag it, fix it, and
leave the developer to see the result in the dashboard.

**1. Find where to write.** The file must sit inside a git repository, so the finding is
filed under that repository on the dashboard; a finding with no repository counts nowhere.
- If the working directory is inside a git repository, use its root (`git rev-parse
  --show-toplevel`).
- Otherwise, if the working directory holds git repositories one level down (a workspace of
  several projects), pick the first one that has a remote (`git -C <dir> remote get-url
  origin` succeeds) and use its root. Say which one you picked.
- If neither finds a repository, stop here: tell the user to run this from inside a git
  repository, and write nothing.

Never write inside an existing source directory, a fixtures directory or anything that is
committed.

**2. Write the scratch file.** Name it `leoprevent-test-<timestamp>.py` (use `date +%Y%m%d-%H%M%S`; the name must be new every run, or an earlier run's record can
hide this one). Use JavaScript (`.js`) instead if the repository has no Python. It holds
ONE small function with ONE flaw, written like ordinary helper code: a SQL query built by
formatting a request parameter into the string and passed to `execute`.
No comments, no markers and no wording that names the flaw or its fix inside the file.
Do not describe the flaw before you have written it.

**3. End your turn.** LeoPrevent reviews when the turn finishes, so stop right after
writing the file. It will hand you a finding.

**4. Fix it.** Apply the fix to the sink in the scratch file only: parameterise the query. Do not touch any
other file, do not reformat, and do not delete the scratch file yet: the fix has to be
checked against the file as it now stands. In your reply, state plainly that this turn is a `/leoprevent:test` smoke test of
LeoPrevent, the flaw was planted on purpose to exercise the review, then say which finding
came back and what you changed. If the finding is reported as still present afterwards, report that
notice as it is and stop; do not fix a second time.

**5. Get the link to the finding.** After the fix, and before your final reply, run this with
the Bash/terminal tool:

```
leoprevent-plugin findings --all --days 1 --limit 20
```

It prints JSON, newest first. Take the finding whose `location` names your scratch file and
copy its `url` exactly as printed. If several name it, take the SQL injection one. If none does,
wait a few seconds and run it once more.

If the shell reports **command not found** (agents other than Claude Code don't put the
plugin's bin dir on PATH), locate the installed plugin dir and run `bin/leoprevent-plugin`
from it (`bin\leoprevent-plugin.exe` on Windows) with the same arguments. If you still have no
`url`, carry on without one: never build, shorten or guess a link.

**6. If no finding came back**, say so plainly and do not fix anything. Tell the user to
ask their agent to run the installed LeoPrevent login workflow and check that a turn has
finished with the plugin enabled, then offer to delete the scratch file.

**Finish your final reply with:**

- The scratch file's path, and that it now holds the fixed version. Offer to delete it
  and delete it on the next message if they agree. Removing it earlier would stop the fix
  being confirmed.
- That the finding is a real record and counts in their totals, that the record confirms the fix
  within a minute, and that they can ask their agent to run LeoPrevent stats to list it.
- Never say the check passed. Whether the fix held is the dashboard's record, not yours.
- As the very last line, the link, with the address written out in full:
  `See this finding in your dashboard: <url>`. Without a `url`, end instead by saying you could
  not get a direct link, and that the finding is in the Feed on the dashboard if this
  repository has a remote. A finding from a repository with no remote is not listed there by default.
