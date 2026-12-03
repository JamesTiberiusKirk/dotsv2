-- deathstar: nvidia desktop, Artix/runit.
-- Every screen rule comes from monitors.lua, which reads the layout saved per
-- physical monitor (~/.local/state/hypr/layouts/). Arrange the screens, then
-- `~/go/bin/archangel mon save` to keep it.
dofile(os.getenv("HOME") .. "/.config/hypr/monitors.lua")
