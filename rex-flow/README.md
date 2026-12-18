# Rex Flow

rex-flow is now part of
[raptorpack](https://github.com/evgeny-golubev/raptorpack). This folder only
holds a stub, so a Rex config that still loads `extensions.rex-flow` keeps
working. The stub adds one palette action, "rex-extensions moved to
raptorpack: how to install" (`rex_extensions_moved`). Rex's log is silent
while a config loads, so look for the action.

Install raptorpack and set it up:

```sh
brew install evgeny-golubev/tap/raptorpack
raptorpack setup
```

`raptorpack setup --import` also copies your 1.x chats. Hub, the agents chat
and the Agent Dashboard are raptorpack commands now.

Tag `v1.10.0` and branch `v1` keep the old code. To stay on 1.x, follow
"Staying on 1.x" in
[Coming from rex-extensions 1.x](../README.md#coming-from-rex-extensions-1x).
