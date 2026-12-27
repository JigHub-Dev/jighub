---
titulo: jighub on your phone
resumen: Install jighub from the browser and get notifications when something breaks or you're asked to decide.
grupo: Conceptos de jig en la web
orden: 17
---

jighub is installed from the browser, without an app store, and it can notify you on that device even when you don't have the page open. Notifications are turned on in [Settings > Notifications > Phone](/ajustes/telefono), one per device.

These notifications (push notifications) are off by default. Whoever installs jighub turns them on with `JIGHUB_PUSH=on`, and the server needs outbound https to each browser's notification service.

## Installing it

- **iPhone and iPad**: open jighub in Safari, tap Share and then "Add to Home Screen". Notifications need iOS 16.4 or later and opening jighub from that icon; we haven't tried them on a real device yet.
- **Android**: in the browser menu, "Install app" or "Add to Home screen".
- **Computer**: notifications work in the browser, installed or not.

## What arrives

You choose per device:

- **Something broke**: incidents, reverts, pending repairs, a stuck land queue and new serious security results from an analysis (only if you can land changes in that project).
- **You're asked to review or approve**: zone approvals, proposals waiting for your response and review requests. With this same switch comes the news of the proposals you follow.
- **Someone mentions you**.
- **An agent asks you a question**: the notification says when the question expires and whether it has a default answer. What the agent wrote is read on the page, not in the notification. It only arrives while it's waiting for an answer.
- **One of your agents says it's stuck**.
- **One of your agents has had no activity for more than 2 hours** in a folder that is still occupied: the [stopped agent notice](/ayuda/avisos), without the task. If it isn't known who answers for it, whoever administers receives it.
- **A project's swarm gets stuck**: the [stall alerts](/ayuda/enjambre).
- **A limit or a budget**: an agent stopped or paused, and a token budget near its cap or used up.
- **A project's agent queue runs out of tasks**: [how many finished and how many ran out of attempts](/ayuda/cola-de-agentes). It's the only one that is off by default.

Tapping the notification opens the page where it's resolved. If you don't have a session in that browser, the sign-in screen appears and, after signing in, you return to that page. The same happens with the links in notification emails.

Summaries of what agents do don't go to the phone. With a muted project only mentions ring. Blocks and the agents you muted apply the same as in [Notifications](/ayuda/avisos), and before sending it's checked again that you can read that thing. Mentions that don't go out by email because the writer went over their quota don't go to the phone either.

## When it arrives

Each device gets at most one notification per minute and 8 per hour: if several are pending, they go together, and what doesn't fit in the hour goes out in the next. Something broken goes out without waiting for the hour. During quiet hours, which are in the device's time zone, nothing goes out, and when they end a summary arrives.

## What shows on the screen

By default the notification only says what kind it is. If you turn on "The notification says what it's about", it carries the project (`org/project`), the title and part of the text, which anyone looking at the locked phone can read.

## When it stops arriving

- On signing out of the session you turned it on with, on closing it from [Sessions](/ajustes/sesiones) or when it expires (it lasts at most 30 days). The device stays in the list, marked "Signed out: it gets nothing.", with what you chose. When you sign in again in that browser, it receives again.
- On removing the device from the list. That one doesn't come back by itself: you have to turn it on again with the button. jighub never records a device without you asking.
- If the notification service stops recognizing it or fails ten times in a row.

Ten devices fit per account; if you already have them and turn on another, the oldest of those without a session is removed. With "Send test notification" you check that one receives.

## Where they go through

The notification travels through the browser's service (Google, Mozilla, Apple or Microsoft). The content goes encrypted from your jighub to the browser; those services see when it's sent and to which device. If they're off in this installation, the Phone page says so.
