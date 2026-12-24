-- Loaded from Rex's init.lua: require("extensions.raptorpack.config").
if not rex.plugin then
	rex.log("raptorpack: needs Rex Server 1.1 or newer (rex.plugin is missing)")
	return
end

rex.plugin({ name = "raptorpack", module = "extensions.raptorpack" })
require("extensions.raptorpack.actions")
