-- Rex runs Lua 5.1.
std = "lua51"
globals = { "rex" }
-- The tests swap os.getenv for a fake one.
files["raptorpack/test_*.lua"] = { globals = { "os" } }
