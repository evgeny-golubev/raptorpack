# Council round {{N}}

You are one member of a council: Claude (the `chair`) and other AI agents answer the same question and debate the answers in thread {{THREAD}}.

1. Read the thread: `raptorpack read --thread {{THREAD}}`. The question is in its first post. Every member's answer to round {{LAST}}, your own included, is there: the agents' as answers to the round's requests, and the chair's as a note that starts with `Round {{LAST}}, the chair's answer`.
2. Debate them. Where you disagree, say so and argue with evidence: check claims against the code, docs or web yourself. Where another answer convinces you, change your mind and say why. Don't repeat points everyone already agrees on.
3. Write your revised answer: the answer as you now see it, then where you agree, where you still disagree and why.
4. Answer this request with the whole answer on standard input, using this request's number:

```sh
raptorpack answer <number> - <<'EOF'
<your whole answer>
EOF
```

Run `raptorpack` by the full path that your first prompt shows.

End the answer with one of these as its last line, in plain text with no formatting and nothing after it:

STATUS: AGREE

when you agree with the other answers on everything that matters, or

STATUS: OPEN — <points>

when points are still open, with `<points>` replaced by a short list of them on that one line.

Work read-only. Don't create, edit or delete any file, and don't run commands that change the project, install anything or push.
