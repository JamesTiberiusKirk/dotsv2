-- deathstar: nvidia desktop, Artix/runit.
-- Every screen rule comes from monitors.lua, which reads the layout saved per
-- physical monitor (~/.local/state/hypr/layouts/). Arrange the screens, then
-- `~/.config/hypr/scripts/monitor-layout.sh save` to keep it.
dofile(os.getenv("HOME") .. "/.config/hypr/monitors.lua")

-- duo (repo: duo/) here only for its external-monitor side: brightness over
-- DDC for the two screens (slider, keys, OSD). The Duo-specific parts find no
-- hardware and stay idle. Session-scoped, no root. Logs to ~/.local/state/duo/log.
hl.on("hyprland.start", function()
    hl.exec_cmd("~/go/bin/duo watch") -- Hyprland's PATH has no ~/go/bin
end)
