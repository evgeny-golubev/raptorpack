-- Helpers the agent adapters share. Works in `rex do` scripts and in the
-- config, which both have rex.exec.
local U = {}

U.home = os.getenv("HOME") or ""

function U.read_json(path)
	local f = io.open(path, "rb")
	if not f then
		return nil
	end
	local text = f:read("*a")
	f:close()
	local ok, value = pcall(rex.json.decode, text)
	return ok and value or nil
end

--- The last `bytes` of a file, or nil when it can't be read.
function U.tail(path, bytes)
	local f = path and io.open(path, "rb")
	if not f then
		return nil
	end
	local size = f:seek("end")
	f:seek("set", math.max(0, size - bytes))
	local text = f:read("*a") or ""
	f:close()
	return text
end

--- A path's last part.
function U.basename(path)
	return (tostring(path or ""):match("[^/]*$"))
end

--- Drops the entries of a cache of { at = ... } older than ttl seconds,
--- which would not be used again.
function U.expire(cache, now, ttl)
	for key, hit in pairs(cache) do
		if now - hit.at >= ttl then
			cache[key] = nil
		end
	end
end

--- Runs a command and returns rex.exec's result, or nil. The sidecar panel
--- replaces this with a runner that doesn't block its key reads.
function U.exec(argv)
	local ok, r = pcall(rex.exec, argv, { timeout = 5 })
	return ok and r or nil
end

--- Seconds from ps's etime: [[dd-]hh:]mm:ss.
function U.etime(text)
	local d, rest = tostring(text or ""):match("^(%d+)%-(.+)$")
	rest = rest or tostring(text or "")
	local seconds = 0
	for n in rest:gmatch("%d+") do
		seconds = seconds * 60 + tonumber(n)
	end
	return seconds + (tonumber(d) or 0) * 86400
end

--- A process's full command line, or nil. Rex reports only argv[0].
function U.args(pid)
	local r = pid and U.exec({ "/bin/ps", "-ww", "-o", "args=", "-p", tostring(pid) })
	local args = r and r.ok and r.stdout:gsub("%s+$", "") or ""
	return args ~= "" and args or nil
end

--- When a process started, in seconds since 1970, or nil.
function U.started(pid, now)
	local r = pid and U.exec({ "/bin/ps", "-o", "etime=", "-p", tostring(pid) })
	local etime = r and r.ok and r.stdout:match("%S+")
	return etime and ((now or os.time()) - U.etime(etime)) or nil
end

--- A string as an SQL literal.
function U.quote(s)
	return "'" .. tostring(s):gsub("'", "''") .. "'"
end

--- The rows of a read-only query, as tables, or nil when sqlite3 fails.
function U.sqlite(db, query)
	local r = U.exec({ "/usr/bin/sqlite3", "-readonly", "-json", db, query })
	if not (r and r.ok) then
		return nil
	end
	if not r.stdout:match("%S") then
		return {}
	end
	local ok, rows = pcall(rex.json.decode, r.stdout)
	return ok and type(rows) == "table" and rows or nil
end

--- From a terminal's program_status records: the root record (the one
--- without an id), or nil, and the first record that is blocked, or else the
--- first that is in error, or nil.
function U.root_status(records)
	local root, blocked, failed
	for _, r in ipairs(records or {}) do
		if r.id == nil and not root then
			root = r
		end
		if r.state == "blocked" then
			blocked = blocked or r
		elseif r.state == "error" then
			failed = failed or r
		end
	end
	return root, blocked or failed
end

--- Seconds since 1970 of a UTC date and time. Counted from the date itself,
--- as os.time would apply today's daylight saving to any date.
function U.epoch_utc(y, mo, d, h, mi, s)
	y, mo = tonumber(y), tonumber(mo)
	-- Days since 1970-01-01, from Howard Hinnant's days_from_civil.
	if mo <= 2 then
		y, mo = y - 1, mo + 9
	else
		mo = mo - 3
	end
	local era = math.floor(y / 400)
	local yoe = y - era * 400
	local doe = yoe * 365 + math.floor(yoe / 4) - math.floor(yoe / 100) + math.floor((153 * mo + 2) / 5) + tonumber(d) - 1
	local days = era * 146097 + doe - 719468
	return days * 86400 + tonumber(h) * 3600 + tonumber(mi) * 60 + tonumber(s)
end

local function zone_offset(zone)
	local sign, oh, om = zone:match("^([+-])(%d%d):?(%d%d)$")
	return sign and (tonumber(oh) * 3600 + tonumber(om) * 60) * (sign == "-" and -1 or 1) or nil
end

--- Seconds since 1970 of an RFC 3339 time, such as 2026-11-30T19:17:20.2+01:00,
--- or nil when it isn't one.
function U.rfc3339(text)
	local y, mo, d, h, mi, s, zone = tostring(text or ""):match("^(%d+)-(%d+)-(%d+)[Tt ](%d+):(%d+):(%d+)[%.%d]*(.*)$")
	if not y then
		return nil
	end
	local offset = zone_offset(zone) or ((zone == "Z" or zone == "z") and 0)
	if not offset then
		return nil
	end
	return U.epoch_utc(y, mo, d, h, mi, s) - offset
end

--- Seconds since 1970 of a timestamp that starts YYYY-MM-DDTHH:MM:SS, or nil.
--- A numeric offset after it counts; anything else is taken as UTC.
function U.timestamp(text)
	local y, mo, d, h, mi, s, zone = tostring(text or ""):match("^(%d+)-(%d+)-(%d+)T(%d+):(%d+):(%d+)[%.%d]*(.*)$")
	if not y then
		return nil
	end
	return U.epoch_utc(y, mo, d, h, mi, s) - (zone_offset(zone) or 0)
end

--- A hex colour ("#D97757") as { r, g, b }.
function U.rgb(hex)
	local r, g, b = tostring(hex or ""):match("#?(%x%x)(%x%x)(%x%x)")
	return { tonumber(r, 16) or 0, tonumber(g, 16) or 0, tonumber(b, 16) or 0 }
end

return U
