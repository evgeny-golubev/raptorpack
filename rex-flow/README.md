# Rex Flow

rex-flow is now part of
[raptorpack](https://github.com/evgeny-golubev/raptorpack). This folder only
holds a stub, so a Rex config that still loads `extensions.rex-flow` keeps
working and logs where rex-flow went.

Install raptorpack and set it up:

```sh
brew install evgeny-golubev/tap/raptorpack
raptorpack setup
```

`raptorpack setup --import` also copies your 1.x chats. Hub, the agents chat
and the Agent Dashboard are raptorpack commands now.

To stay on 1.x, use tag `v1.10.0` or branch `v1`, which keep the old code:

```sh
git -C ~/.config/rex/extensions checkout v1
```
