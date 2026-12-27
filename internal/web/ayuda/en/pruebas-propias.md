---
titulo: Your project's tests
resumen: Why this server doesn't run your project's tests.
grupo: Empezar
orden: 5
solo: nube
---

On GitHub, Actions runs the tests for you. Not here: this server stores projects and runs nothing they contain.

## Why

A project's tests are commands someone wrote in a file (`jig.toml`). This server is shared by projects of people who don't know each other. If it ran those commands, one project could read or change the others' code.

So your changes land on the trunk and stay **untested** until a machine of yours, a *runner*, tests them.

## With a machine of yours

{{runner}}

## What your machine runs

Only what belongs to the projects you check when registering it or add later from its page. None comes checked and none is added by itself: not those you create later, those transferred to you or those you are invited to.

In a project you checked, what lands on its trunk runs, whether you wrote it or anyone with permission to land changes there. Only check projects whose people you trust.

What someone without that permission proposes doesn't reach your machine until you approve it in the proposal ("Approve running tests for version", followed by the number, or `jh propuesta aprobar-pruebas org/proyecto 7 --version 2`). Nobody else can approve it for you, and meanwhile the proposal shows as "untested". The approval applies to that version: if another one is uploaded, you have to give it again and you get a notification. If the project is tested by machines of two people, those proposals stay untested. Merging a proposal puts its code on the trunk, and the trunk is tested.

A project with no assigned machine uses nobody's: it stays "untested".
