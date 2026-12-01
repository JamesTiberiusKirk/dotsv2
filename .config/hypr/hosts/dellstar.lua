-- dellstar — intel laptop, Artix/runit.
-- Every screen rule comes from monitors.lua. The panel's pinned scale=1 (so a
-- reload does not fall back to DPI auto-scale) is this host's default there:
-- archangel/monconf.go monDefaults, mirrored in monitors-legacy.lua.
dofile(os.getenv("HOME") .. "/.config/hypr/monitors.lua")
