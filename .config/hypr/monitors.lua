-- The one place screen state becomes hl.monitor rules. Nothing else emits them.
--
-- Run by every config load (hosts/<host>.lua dofile()s it) and live by every
-- writer, which changes its own state file and then re-runs this:
--   hyprctl eval 'dofile(os.getenv("HOME").."/.config/hypr/monitors.lua") return ""'
--
-- A shim. The rules are worked out by `duo mon conf --hypr` (duo/monconf.go),
-- which prints them as Lua. That command is a pure calculation: kernel files and
-- state files in, rules out. It never calls hyprctl or the duo daemon, because
-- Hyprland is busy running this file and either would wait on itself.
--
-- If duo is missing, slow (2s cap), fails, or prints something that does not
-- load, the previous implementation in monitors-legacy.lua runs instead, so the
-- screens always get rules. The legacy file goes away at the archangel cutover.

local HOME = os.getenv("HOME")
local LEGACY = HOME .. "/.config/hypr/monitors-legacy.lua"
local BIN = HOME .. "/go/bin/duo"
local OK = "-- duo mon conf: ok" -- duo's last line: proof the run was not cut short

-- Outside Hyprland (`lua monitors.lua`) there is no `hl`: the legacy file's dry
-- run prints the rules and refreshes the connector -> identity map.
if not hl then return dofile(LEGACY) end

local function from_duo()
    local probe = io.open(BIN, "r")
    if not probe then return nil end
    probe:close()
    local p = io.popen("timeout 2 " .. BIN .. " mon conf --hypr 2>/dev/null")
    if not p then return nil end
    local out = p:read("*a") or ""
    p:close()
    -- the exit status is not portable across Lua versions; the sentinel is
    if out:sub(-(#OK + 1)) ~= OK .. "\n" then return nil end
    local chunk = (load or loadstring)(out, "duo mon conf")
    if not chunk then return nil end
    return pcall(chunk)
end

if not from_duo() then dofile(LEGACY) end
