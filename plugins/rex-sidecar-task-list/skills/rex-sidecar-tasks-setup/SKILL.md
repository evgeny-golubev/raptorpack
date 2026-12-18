---
name: rex-sidecar-tasks-setup
description: Sets up the task tabs of the Rex sidecar pane, raptorpack's Tasks and Reminders plugins, step by step, with Google Tasks or Apple Reminders. Use it when the user asks to set up, connect or fix the sidecar Tasks, Google Tasks or Reminders tab, Google Tasks or Apple Reminders for the sidecar, or when the tab or a task action says "is off", "not set up", "sign-in needed", "access to Reminders needed", "access denied" or "sign-in failed".
---

# Rex sidecar tasks setup

The Rex sidecar pane has two task tabs: **Tasks** (Google Tasks) and **Reminders**
(Apple Reminders). Each is a raptorpack plugin, off until the user turns it on.
Guide the user through setting up the one they want. Check
what is already done yourself, then give the user one step at a time. After
each step the user takes in the browser or in the tab, stop and wait for them
to say it is done. Keep each message short: what to open, what to type or
click, and what they should see.

- When `raptorpack` isn't found, use its full path.
- In Codex and agy, the sandbox doesn't let raptorpack reach its daemon. The
  command then says to run it again outside the sandbox: do that.

Never print or ask for secrets:

- Never ask the user to paste a client ID, client secret, token or the
  contents of a JSON file into the chat.
- Never run `security` with `-w` or `-g`, and never `cat` or read the
  downloaded `client_secret_*.json` file or the plugins' state files
  (`tasks_state.json`, `reminders_state.json`).
- Send task output to `/dev/null` or count it; do not show the user's tasks
  unless they ask.

## 1. Check the state

Run these checks first, in one Bash call, and change nothing:

```sh
command -v raptorpack >/dev/null && echo "raptorpack: present" || echo "raptorpack: missing"
raptorpack plugin list 2>&1 | grep -E '^(tasks|reminders) '
security find-generic-password -s google-tasks-client -a client >/dev/null 2>&1 && echo "google client: stored" || echo "google client: missing"
security find-generic-password -s google-tasks-client -a refresh_token >/dev/null 2>&1 && echo "google sign-in: stored" || echo "google sign-in: missing"
```

The second column of `plugin list` says whether a plugin is `on` or `off`.
Then, for each plugin that is on, call its `list` action and keep only its
exit code and its first error line:

```sh
raptorpack plugin call tasks list >/dev/null 2>"$TMPDIR/sidecar-tasks-check.txt"; echo "exit code: $?"
head -1 "$TMPDIR/sidecar-tasks-check.txt"; rm -f "$TMPDIR/sidecar-tasks-check.txt"
```

For Reminders, run `raptorpack plugin call reminders list` the same way.

Read the results:

| Result | Meaning | Go to |
| --- | --- | --- |
| raptorpack missing | raptorpack is not installed | 2 |
| both plugins off | No task tab chosen yet | 3 |
| exit code 0 | Set up and working | 7 |
| "is not set up", or google client missing | Google Tasks is not set up | 5 |
| "sign-in needed", google client stored | Google sign-in is missing or ended | 6 |
| "access to Reminders needed" | macOS access to Reminders not granted | 4 |
| any other error | Read the error line; see "If something goes wrong" | 8 |

Tell the user in one or two lines what is already done and what is left.
When everything works, say that the tab is already set up, name it, and
stop. Do not change anything.

## 2. Install raptorpack

Tell the user to install raptorpack and run `raptorpack setup` in a
terminal. Until the release it is built from the rex-extensions repository,
as `docs/raptorpack/developing.md` says under "Building". Check again with
`raptorpack plugin list`, which then lists `tasks` and `reminders`.

## 3. Choose and turn on a plugin

Ask which source the user wants:

- **Reminders** (Apple Reminders): no setup. Best when the user already keeps
  tasks in Reminders, or wants to start in a minute. The rating is the
  reminder's Priority; there are no steps (subtasks).
- **Google Tasks**: about 10 minutes of setup in Google Cloud, once. It has
  steps, and syncs with Google's apps.

Both can be on at once. Once the user has chosen, turn the plugin on:

```sh
raptorpack setup --yes --only plugin-reminders   # or plugin-tasks for Google Tasks
```

It prints `Installed: Reminders plugin.` or `Installed: Tasks plugin.`, and
the next steps. Its tab shows in the sidecar's tab bar once raptorpack has read
the change. For Reminders, go to 4; for Google Tasks, go to 5, or to 6 when
the client is already stored.

## 4. Allow access to Reminders

macOS asks once for access to Reminders; the user allows it. If the tab shows
"Access to Reminders needed", the user presses `L`, or allows it in System
Settings, Privacy and Security, Reminders. In the tab, `l` chooses which
lists show and the list new tasks go to. Then go to 7.

## 5. Set up Google Tasks

One step per message. Wait for the user after each one. If the user already
has a project or a client from an earlier try, skip the steps they have done.

1. **Create a project.** Open https://console.cloud.google.com/projectcreate.
   Project name: anything, such as `Sidecar Tasks`. Click **Create**. When it
   is made, check that the project picker at the top of the page shows it.
2. **Enable the Google Tasks API.** Open
   https://console.cloud.google.com/apis/library/tasks.googleapis.com, check
   that the new project is selected at the top, and click **Enable**. The
   page then shows "API Enabled" or the API's details page.
3. **Set up the Google Auth Platform.** Open
   https://console.cloud.google.com/auth/overview and click **Get started**.
   - App name: `Sidecar Tasks`. It must not contain the word "Google".
   - User support email: the user's own address.
   - Audience: **External**.
   - Contact information: the user's own address.
   - Agree to the Google API Services User Data Policy, click **Continue**,
     then **Create**.
4. **Add a test user.** Open https://console.cloud.google.com/auth/audience.
   Leave the publishing status at **Testing**. Under **Test users**, click
   **Add users**, enter the Google address whose tasks the tab will show,
   and click **Save**.
5. **Create the client.** Open https://console.cloud.google.com/auth/clients
   and click **Create client**. Application type: **Desktop app**. Name:
   `Sidecar Tasks desktop`. Click **Create**. In the dialog that shows the
   new client, click **Download JSON**. The file goes to Downloads as
   `client_secret_<numbers>-<letters>.apps.googleusercontent.com.json`.
6. **Store the client.** When the user says it is downloaded, find the file:

   ```sh
   find ~/Downloads -maxdepth 1 -name 'client_secret_*.json' -exec ls -t {} +
   ```

   It lists the newest first.

   - No file: ask where the browser saved it, and use that path. Ask for the
     path only, never the contents.
   - Several files: say so, and use the newest unless the user names another.

   Import it, and delete the file only when the import succeeds:

   ```sh
   raptorpack plugin-run tasks import-client "<path>" && rm "<path>"
   ```

   It prints `Stored the client in the Keychain.` Tell the user the client is now in the macOS
   Keychain, under `google-tasks-client`, and the download is deleted.

Then go to 6.

## 6. Sign in to Google

Tell the user what will happen before running the command:

1. The browser opens Google's account chooser. Choose the account added as
   test user.
2. Google shows "Google hasn't verified this app". This is expected for an
   app of one's own: click **Advanced**, then **Continue** (it may read **Go
   to Sidecar Tasks (unsafe)**).
3. Google asks to let Sidecar Tasks see and change the user's tasks. Tick the
   box if one is shown, and click **Continue**.
4. The browser shows "This window can be closed." The command then says
   whether the sign-in worked.

Tell the user too: if the browser shows "Access blocked" or "Error 403:
access_denied", Google will not answer the command. They then press `Esc` in
Claude Code to stop the wait and say what they saw; the fix is in 8.

Then run the sign-in. It waits up to 5 minutes, so give the Bash call a
timeout of 330000 ms:

```sh
raptorpack plugin-run tasks login
```

It prints `Signed in to Google Tasks.` on success. On failure, see "If
something goes wrong". The user can also press `L` in the Tasks tab, which runs the same sign-in.

## 7. Verify

Count the lists and open tasks through the plugin's `list` action, without
showing them. For Reminders, use `reminders` instead of `tasks`:

```sh
f="$TMPDIR/sidecar-tasks-list.json"
if raptorpack plugin call tasks list > "$f" 2> "$f.err"; then
  i=0; while n=$(plutil -extract "$i.tasks" raw -o - "$f" 2>/dev/null); do echo "list $((i + 1)): $n open tasks"; i=$((i + 1)); done
else
  echo "list failed: $(head -1 "$f.err")"
fi
rm -f "$f" "$f.err"
```

Tell the user it works, with the counts, and that the tab shows the tasks at
its next fetch, or at once after pressing `r` in it. With Google
in Testing, mention once that Google ends the sign-in every 7 days; the tab
then shows "Sign-in needed" and `L` signs in again.

## 8. If something goes wrong

| What the user sees | Cause | Fix |
| --- | --- | --- |
| The app name is rejected in step 3 | The name contains "Google" | Choose a name without it, such as `G Task Client` |
| **Publish app** fails: "configuration is not complete in Branding" | Publishing needs the Branding page complete | Not needed: leave the app in **Testing**. Sign-in then lasts 7 days, and `L` renews it |
| "Error 403: access_denied" or "Access blocked" in the browser, or `login` ends with "sign-in failed: access denied" or "no answer from the browser" | The account is not a test user | Add it under **Test users** at https://console.cloud.google.com/auth/audience, then run `login` again |
| The tab shows the wrong account's tasks, or the user chose the wrong account | Signed in with another Google account | Ask first, then sign out with `security delete-generic-password -s google-tasks-client -a refresh_token`. Make sure the right account is a test user, run `login` and choose that account |
| "Sign-in needed" after about a week | Google ends a Testing app's sign-in after 7 days | Press `L` in the tab, or run `login` |
| "Google Tasks is not set up" | No client is stored | Steps 5.5 and 5.6 |
| "this file is for a Web application client" | The client type is wrong | Create a new client of type **Desktop app** (step 5.5) |
| The client dialog was closed before **Download JSON** | The JSON file was not saved | Create a new Desktop app client and download it from the dialog |
| "HTTP 403" with "has not been used in project" or "is disabled" | The Tasks API is not enabled in the client's project | Step 5.2, with that project selected; wait a minute, then check again |
| "Access to Reminders needed" | macOS access not granted | Press `L` in the tab, or allow it in System Settings, Privacy and Security, Reminders |

If Google Tasks keeps failing, offer the Reminders tab, which needs no setup
(step 3).

Delete the Keychain entries only when the user agrees, and only the one the
fix names. Never delete the state files.
