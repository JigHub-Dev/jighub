---
titulo: Project statistics
resumen: How fast changes land, how many end up green, how long they take and where they clash.
grupo: Conceptos de jig en la web
orden: 19
---

In the project, under **Swarm**, the **Stats** tab (`/{org}/{project}/estadisticas`) shows the last 7, 30 or 90 days of the trunk.

## What each figure means

- **Landed**: changes that landed on the trunk in that time.
- **Green**: those already covered by a green test run and not reverted.
- **Untested**: neither reverted nor covered yet by a green run.
- **Reverted**: those taken out of the trunk.
- **Time to green**: from when the change landed until the first green run jighub recorded. It's the median: half took less.
- **Conflicts**: land attempts that couldn't go through because they clashed with another change. Counted since jighub keeps them.

The figures show in total, by agent, by person and by folder. A change that touches several folders counts in each one. The tables are in **alphabetical order**: they describe the work, they rank no one.

## Who sees what

You need to be able to read the project. Figures by person and conflicts are only seen by members. Someone who hid their profile doesn't appear with their account.

## What the spend yields

In **Token spend** (linked from here), project members see what was declared crossed with what landed: how many changes have attributed spend, tokens per change (total and median), how many of them were reverted and what part of the spend has no change number, in total, by model and by who sent it. It downloads as CSV from the same page or with `jh gasto csv {org}/{project}`. It's what each one sent, not a measurement: some spend may be missing.

## Most expensive issues

Members see the ten issues with the most declared tokens in the period, by the change number they were sent with, with their changes, reverts, failed attempts and handovers, and how much of the spend can't be attributed to any issue. A change of several issues counts whole in each. Go into each issue to see its **What it cost**. The same with `jh estadisticas coste {org}/{project}`.

## Review

Only for members, and only for principal. It says how much of what lands is looked at by a person:

- **Seen before**: a person gave an opinion on its proposal before merging it.
- **Seen after**: a person marked it reviewed or raised a concern once it was in.
- **Only by agents** and **Unreviewed**: no person has looked at it. An agent's review doesn't count as a person's, and the author's own doesn't count.
- **Time to first review**, **Time to approval** and **Time to merge**: median and 90th percentile (9 out of 10 took that or less). For changes, from when they landed; for proposals, from when they were opened (with the time in draft). With 30 or 90 days they also show by week.
- **Waiting the longest**: the 20 open and ready proposals that have been stalled longest, and whom they're waiting for: the author (changes were requested), whoever has a pending review, a zone's approval, whoever merges it or, if no one in particular, someone to review it. It doesn't depend on the period.
- **Rules skipped**: changes that landed without `check`, those that landed during a freeze window, freeze passes granted and deployment waits skipped.

The total and by kind of author (people, agents and without a linked account) are shown, never per person (the list of those waiting does name who is being waited for, like the proposal itself). Reverts and time back to green are above and in Incidents. It downloads as CSV from the same panel, with `jh estadisticas revision {org}/{project}` (`--csv`), through the MCP tool `review_metrics` or at `GET /api/v1/projects/{org}/{project}/stats/review?days=30`.

## Other trunks

From a trunk's page, **Stats** shows the lands per day and the figures by agent and by person of what landed on it since it was born. Time to green, tests, folders and conflicts are only calculated on principal.

## Limits

In a very busy project only the 10,000 most recent trunk movements count, and the screen warns about it. Figures may be up to a minute behind. Over the API: `GET /api/v1/projects/{org}/{project}/stats?days=30`. Change figures download as CSV from the page itself, with `jh estadisticas csv {org}/{project}` or by adding `format=csv` to that address.

## Traffic

Whoever can change the project's settings has, next to Stats, the **Traffic** page: how many times the project's pages were opened in the last 14 days (in UTC time). Others don't see it.

| Figure | What it is |
|---|---|
| Visits | Web pages of the project served to a person in a browser. |
| Unique visitors | How many different browsers there were each day. The sum of several days isn't the total of different people. |
| Most viewed pages | The project's paths with the most visits, without what comes after the question mark. |
| Where they come from | The domain of the site that had the link, never the specific page. The installation's own doesn't appear. |

The API, what comes in with a token, obvious bots, refreshes of an already open page and the Traffic page itself don't count. jig clones and syncs don't go through jighub and don't show. Downloads of a release's files are seen in **Releases**.

The IP, browser, cookies and account of visitors aren't stored. To count unique ones a fingerprint is used with a salt that changes every day and lives only in the server's memory. That's why the figure is approximate: after a restart, or with several servers, the same person can count more than once.

Different pages and domains have a daily cap; what doesn't fit shows as "Other". Figures may be a minute or two behind. When a project is transferred, the referrer domains are deleted. Whoever installs jighub can turn off counting with `JIGHUB_TRAFFIC=off`. Over the API: `GET /api/v1/projects/{org}/{project}/traffic`, with the `project.settings` permission.
