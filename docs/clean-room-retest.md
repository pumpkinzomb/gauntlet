# Clean-room re-verification of findings

Off by default. With `ARTEX_CLEAN_ROOM_RETEST=on` (also `1`, `true` or `yes`) in the
environment of the server, a high or critical finding is reproduced by a separate
session before it is marked verified. The session is given the recorded exchange and
nothing of what was claimed about it, so it cannot simply agree with the report.

## When it runs

`update_finding_report` is the only place that marks a finding verified, once the
quotes of the report were found in the bound proof traffic. With the switch on, a high
or critical finding that passes this check is stored as `unverified` with a note, and
the server starts a retest. A class that the server's own replay decides (SSTI) never
gets one: what the replay confirmed, refuted or left undecided stands, and a run still
under way is overtaken by it. The report is saved, the call returns at once, and the task
goes on. Medium and lower findings, and findings that are verified already, are not
affected.

The session obeys the task of the finding, like a replay:

- it waits while the task is paused or a host of the finding bans this client, for 24
  hours at most. When either happens on the way, the session is stopped. A task that has
  ended no longer asks a host whether its ban is over, so there the run ends at once;
- it reaches hosts in the operator-approved scope of the task only, and the block rules,
  the target gate and the egress policy of the task apply. The gates are asked before
  each tool call and again by the recording proxy for each request; a refused request is
  neither sent nor recorded;
- its requests are recorded as `retest-<conversation>`, and the answers count for the
  bans of the task;
- traffic capture has to be on, or no session starts.

The retest is an ordinary row of the retest history, run by the retest agent. It needs
that agent enabled, its two tools bound, and a model for it. When one of them is
missing, the finding stays unverified and its note says which.

## What the session gets

- up to three proof or verification exchanges: method, URL, request head and body, the
  names of the headers that carry an identity, and the expected status;
- the quotes that were found in the responses, as what its own response must show;
- the constraints of the task and the rules of the session.

It does not get the name, class, severity, summary, evidence or report of the finding,
nor the notes on its traffic. Tools that could show them (findings, graph nodes,
traces, recorded traffic, other MCP servers) are left out of the session. It keeps the
shell, the HTTP tools, the file tools and the browser. Request heads can hold session
cookies, which the session needs to send the request as the same identity; as in any
retest they are given to the model.

## What confirms a finding

All of these:

1. the session ends normally with the verdict `reproduced`, which needs a negative control;
2. a request with the method, host and path of a proof exchange was recorded while the
   session ran;
3. for cross-site scripting, the marker of the run came back from script that ran in the
   browser on a page of the target: a dialog, or a line of the console log. The server
   makes a new marker for each run and looks for it itself. Text of the page does not
   count, and the tools that run the script of the agent in the page are left out;
4. the evidence did not change during the run, and the finding was not closed.

The finding then becomes `verified` with the note `confirmed by clean-room retest #N` and
the confirmation method `clean-room`. `replay` is kept for what the server reproduced
itself: here the verdict is a model's, and the server only checks that its request was
sent. When no browser is configured, the browser check is skipped and the note says so.

Every other end (inconclusive, failed, stopped, 30 minutes over, server restarted)
stores no verdict, also when the session had recorded one before it was stopped. It leaves the finding as it was: visible, unverified, with the reason in its note. A
clean-room session cannot mark a finding fixed.

## Limits

- Two sessions run at the same time; others wait as pending retests.
- A run that reached a conclusion is final for that version of the evidence. A run that
  was cut short may be repeated once. A finding gets five runs at most, over all
  versions of its evidence. New runs start only from a saved report, never by themselves.
- A session may send a POST again. `ARTEX_VERIFY_REPLAY_POST` and the mutation lease of
  the stateful target guard apply to replays, not to sessions.
- `RawHTTP` and `RaceHTTP` do not use the recording proxy. The URLs of a call are checked
  before it starts, not each connection. Without the sandbox, a shell command that goes
  around the proxy is not seen, as in any session.
- Without the sandbox the shell can read the files of the host, as in any session, and
  so a report written there.
- A target that changed, or a one-time token that cannot be renewed, ends as inconclusive.
