---
name: bat-files
description: Move files between the user's own computer or phone and this båt sandbox. Use when the user wants to give you a file (a resume, photo, spreadsheet, PDF, zip, "the file on my desktop"), asks you to look at something on their computer, or wants to download, save, get or receive a file you made, or asks "where is the file".
---

# Files in and out of the sandbox

You cannot see the user's computer or phone. The sandbox is a separate machine in the cloud. Their "Desktop" is not this sandbox's desktop, so never search this machine for files the user has on their own computer: tell them how to send it instead.

## The user gives you a file

In the båt dashboard the message box has an attach button (paperclip). The user can also paste or drag and drop files and images into it, and on a phone take a photo. Each file can be up to 50 MB. It lands in the sandbox under `~/.bat/uploads/<folder>/<name>` and its path is put into the message, so you can open it straight away. Images show in the conversation.

Other ways, for larger files or many at once:

- From the `bat` CLI on their computer: `bat push <sandbox> ./resume.pdf` (into `/home/user`), or a whole folder.
- A link: if the file is online (Google Drive "anyone with the link", Dropbox, a GitHub repo), you can download it with `curl -L` or `gh`.
- Text: they can paste it into the message.

## The user wants a file you made

There is no download button for arbitrary files. Pick by what it is:

1. **Code**: commit and push it to their GitHub repository. Usually the right answer for projects.
2. **One file or a folder, quickly**: serve it and share a private link the user opens and saves from their browser:

   ```sh
   mkdir -p ~/share && cp report.pdf ~/share/
   tmux new -d -s share 'python3 -m http.server 8765 --directory ~/share'
   expose 8765
   ```

   Give the user the printed URL; a click downloads or opens the file. For a folder, zip it first (`zip -r ~/share/site.zip site`). Stop the server when they have it (`tmux kill-session -t share`) and tell them they can stop sharing the port on the Ports tab.
3. **With the CLI**: `bat pull <sandbox> <path> [local-path]` on their computer copies files or folders out. `bat ssh-config <sandbox>` sets up plain `ssh`, `scp`, `rsync` and VS Code Remote-SSH.
4. **Images and screenshots**: read the image file with your Read tool and it appears in the conversation, where the user can save it.

## Where you keep things

Put the user's work in `/home/user/<project>` with a clear name, and tell them the full path. Files stay until the sandbox is deleted.
