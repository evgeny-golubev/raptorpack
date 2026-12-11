# Council round {{N}}

You are one member of a council: Claude (the `chair`) and other AI agents answer the same question and debate the answers. The line you were sent gives your name and the exact path of your answer file.

1. Read the question in `{{DIR}}/question.md`.
2. Read every answer from the last round, your own included:

{{PREVIOUS}}

3. Debate them. Where you disagree, say so and argue with evidence: check claims against the code, docs or web yourself. Where another answer convinces you, change your mind and say why. Don't repeat points everyone already agrees on.
4. Write your revised answer: the answer as you now see it, then where you agree, where you still disagree and why.

Work read-only. Don't create, edit or delete any file except your one answer file, and don't run commands that change the project, install anything or push. The one exception is the chat post below.

Save the answer to the path from the line you were sent. End it with one of these as the last non-blank line, in plain text with no formatting and nothing after it:

STATUS: AGREE

when you agree with the other answers on everything that matters, or

STATUS: OPEN — <points>

when points are still open, with `<points>` replaced by a short list of them on that one line.

If this round reached you as a chat message (a `[chat mID …]` line), post the saved file as your reply to that message, with `mID` from the line:

~/.config/rex/extensions/rex-flow/chat post --reply mID --round {{N}} < <your answer file>

If you run as a one-off command and can't write files, print the whole answer instead, ending with that same line. In an interactive session a printed answer is lost. When you got the round in the chat, post the whole answer as your reply instead, with the same `--round`:

~/.config/rex/extensions/rex-flow/chat post --reply mID --round {{N}} <<'EOF'
<your whole answer>
EOF

Else say that you can't write the file.
