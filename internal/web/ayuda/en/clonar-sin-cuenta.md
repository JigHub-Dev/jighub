---
titulo: Cloning a public project without an account
resumen: Copy a public project to your machine with jig, without signing up.
grupo: Empezar
orden: 8
---

On a public project with the **Clone** button you can copy the code and its history without an account. If the button doesn't appear, this
installation requires an account to copy.

1. Install jig. It runs on a Mac with Apple Silicon (not Intel) or on Linux with Ubuntu 24.04 or newer; on Windows, inside WSL2. The commands are in [Connecting jig to this installation](/ayuda/conectar-jig).
2. In the project, open **Clone**, copy the `jig clone …` command and run it in your terminal. You don't need `jig login`.
3. Nothing appears in the folder you are in. `jig clone` ends by saying the `jig … start "task"` command that gives you a folder with the files: its first line is the path.

The copy brings the whole project, the same as a member's. Without an account you can only read: to propose or land changes you have
to sign in to jighub ([how to contribute](/ayuda/contribuir)).
