---
titulo: Sending the code to GitHub, GitLab or another git
resumen: Every trunk change reaches a repository of yours on its own, so your deployments and integrations keep working.
grupo: Conceptos de jig en la web
orden: 18
---

If your deployments (Vercel, Netlify), your actions or other integrations watch a git repository, the project can send it every change that lands on the main trunk. It is under **Project settings > Publishing > Advanced > Git push**. If you do not see that tab, your installation does not support it. On your own installation it comes turned on; in the cloud, off. Whoever installs changes it with `JIGHUB_GIT_PUSH_MIRROR`.

**The code leaves this installation.** The whole trunk is copied, with its history, and at the destination the permissions there apply. That is why only a project owner can configure it, confirming it is them, and it is recorded in the audit log.

## How to set it up

1. Create an **empty** repository at the destination.
2. Paste its address and the branch (for example `main`).
3. Give the credential, with write permission:
   - over `https`, an access token limited to that repository. It is stored encrypted and never shown again;
   - over `ssh`, the project's deploy key: the page gives you the public key, you paste it at the destination allowing writes and press **Retry**. GitHub accepts each key in only one repository: if the project already uses it in another (for the incoming mirror), send over `https`.

Addresses on the internal network and `http` do not work, unless whoever administers the installation allows it (the same rule as for webhooks).

## What is sent

One commit per change (`@N`), with its author and its reason, on the branch you chose. It goes out at most a minute after the change lands. The page shows the last `@N` sent and the last error.

Each release published from the main trunk also leaves a git tag with its name at the destination, on the commit of its `@N`. Only the name and that commit are visible there: neither the release notes nor its files. A newly published release gets there at most a minute later.

**Releases that were already published are not tagged on their own**, because at the destination a tag can publish a package or deploy. The ones you publish after setting up the push are tagged on their own (on a push you already had, those published since jighub started sending tags). For the earlier ones, choose “Also the ones already published” when setting it up, or press “Tag the earlier ones” on the push page later; whoever can configure the push does it.

Tags are **never overwritten**. If the destination already has one with that name on another commit, the push page says which and why: delete it there and press “Retry” if you want the one from here.

Drafts, withdrawn releases (a tag already sent stays) and releases cut from another trunk, which is not pushed, do not go out.

## When it stops

jighub **never forces** the push. It stops, says so on the page and notifies whoever set it up if:

- the destination has commits that jighub did not send (someone committed there, or it was not empty). Use another repository or another branch, or leave the branch as it was, and retry;
- the credential does not allow writing, or the destination rejects the push (protected branch, its own secret scanning);
- the history carries files that `[export] private` in `jig.toml` marks (now or when they landed), or breaks the installation's rules about what may leave the project: then nothing goes out. Since the history is sent, removing the file or the list afterwards may not be enough;
- the project's history was redone and no longer continues what is at the destination. Delete the branch there and retry, or set the push up towards another repository or branch;
- the history is larger than the installation accepts;
- the organization's rules forbid it;
- whoever set it up can no longer adjust the project, or the project is unlinked from jig.

A network failure is retried on its own, each time later, up to once an hour.

## Turning it off

Whoever maintains the project can retry and turn it off, but not change the destination or the token.

**Turn off push** deletes the destination and the token. Deleting or transferring the project deletes them too. What was already sent stays at the destination: revoke the token or the key there if you are not going to use them.

The [API](/ayuda/api) lets you see the status, request a push and turn it off; turning it on is always done from the web. From the terminal, `jh envio-git ver org/project` (and over MCP, `push_mirror`) says what the page says: the last push, the failure, when it is retried and which release tags were not set, and why. Whoever can see the page can see it.
