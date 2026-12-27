# Report template for a finished job

When one or more jobs have finished on godwit, write the report with this template. It has two halves. The person who ran the jobs fills in the upper half, signs it and answers for it. The lower half is exported from the console, and anyone can check it against the project ledger.

Copy the two sections below, fill in the upper half and paste the export into the lower half.

---

## Upper half: filled in and signed by the person who ran it

> K jobs and N agents shared one pool of accounts, and the longest one ran for T hours.

| Item | Answer |
| --- | --- |
| K: how many jobs shared this pool of accounts | |
| N: how many agents in all | |
| T: how many hours the longest-running agent ran | |
| How "one agent" is counted: are sub-agents started by a main agent counted separately? | yes / no |
| Did the jobs finish? | finished / did not finish (where they stopped, and why) |
| The godwit project of each job | |
| Optional: total agent-hours, only in parentheses at the end of the sentence | |
| Signature and date | |

With a total, the sentence reads "K jobs and N agents shared one pool of accounts, and the longest one ran for T hours (X agent-hours in total)". The agent count, T and agent-hours are counted by the person who ran the jobs: godwit sees calls, not agents, so every number in the lower half counts calls and none of them is agent-hours.

## Lower half: exported from the console

In the console, open Projects, open the job's project, choose the time window, click "Export", and confirm "Export" in the dialog. The console saves the project ledger as JSON (format `godwit.project-ledger.v1`, file name like `godwit-ledger-<project>-<first day>_<last day>.json`) and copies the lower half of the report to the clipboard (if the browser blocks clipboard writes, the dialog shows a text box to copy from). When the jobs ran in several projects, export each one.

Paste the clipboard here as it is, without changing a number, and attach the JSON file so others can check it:

```markdown
(paste the export here)
```

The export lists, in order: the project, the time window, the gateway version, the number of calls, calls by ending (retries used up, stalled, out of patience), calls in flight in hours, each wait stage's total, median and p95, account switches, and failures caught by godwit.

- "Retries used up" counts calls that ended `exhausted`, "Stalled" those that ended `stalled`, and "Out of patience" those that ended `deadline_exceeded`.
- "Calls in flight, hours" is the time each call ran inside the window, summed over the calls. It counts calls, not agents, and is not agent-hours.
- Failures caught are failed attempts inside calls that still got an answer.
- Check the export before you share it: it holds project names and error codes, but no individual calls or conversation content.
