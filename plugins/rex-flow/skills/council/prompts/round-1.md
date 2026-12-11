# Council round 1

You are one member of a council: Claude (the `chair`) and other AI agents answer the same question, then debate the answers over the next rounds. The line you were sent gives your name and the exact path of your answer file.

1. Read the question in `{{DIR}}/question.md`.
2. Research it on your own: read the project's code and docs, run read-only commands, and search the web when it helps. Don't look at other members' answers in `{{DIR}}` or their replies in the chat thread; this round is your own view.
3. Write your answer: a direct answer first, then your reasons and the evidence (file paths with line numbers, links, command output). Say what you are unsure about.

Work read-only. Don't create, edit or delete any file except your one answer file, and don't run commands that change the project, install anything or push. The one exception is the chat post below.

Save the answer to the path from the line you were sent. End it with this exact line as the last non-blank line, in plain text with no formatting and nothing after it:

STATUS: DONE

If this round reached you as a chat message (a `[chat mID …]` line), post the saved file as your reply to that message, with `mID` from the line:

~/.config/rex/extensions/rex-flow/chat post --reply mID --round 1 < <your answer file>

If you run as a one-off command and can't write files, print the whole answer instead, ending with that same line. In an interactive session a printed answer is lost. When you got the round in the chat, post the whole answer as your reply instead, with the same `--round`:

~/.config/rex/extensions/rex-flow/chat post --reply mID --round 1 <<'EOF'
<your whole answer>
EOF

Else say that you can't write the file.
