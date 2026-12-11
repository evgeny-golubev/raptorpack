-- Old name of rex-flow, kept so `require("extensions.rex-hub")` in an existing
-- ~/.config/rex/init.lua keeps working. Switch it to:
--   require("extensions.rex-flow")

if rex.log then
	rex.log("warn", 'rex-hub is now rex-flow: change require("extensions.rex-hub") to require("extensions.rex-flow") in ~/.config/rex/init.lua')
end
return require("extensions.rex-flow")
