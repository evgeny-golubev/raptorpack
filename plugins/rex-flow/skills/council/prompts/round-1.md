# Council round 1

You are one member of a council: Claude (the `chair`) and other AI agents answer the same question in this thread, then debate the answers over the next rounds.

1. Research the question below on your own: read the project's code and docs, run read-only commands, and search the web when it helps. Don't read the other posts in this thread yet; this round is your own view.
2. Write your answer: a direct answer first, then your reasons and the evidence (file paths with line numbers, links, command output). Say what you are unsure about.
3. Answer this request with the whole answer on standard input, using this request's number:

```sh
raptorpack answer <number> - <<'EOF'
<your whole answer>
EOF
```

Run `raptorpack` by the full path that your first prompt shows.

End the answer with this exact line as its last line, in plain text with no formatting and nothing after it:

STATUS: DONE

Work read-only. Don't create, edit or delete any file, and don't run commands that change the project, install anything or push.

{{QUESTION}}
