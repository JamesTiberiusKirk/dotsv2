-- binstar — Asus Zenbook Duo UX8406CA, Artix/runit. VM shows Virtual-1 so these rules are inert there.
-- Every screen rule — both panels, the bottom one following the keyboard, and
-- any external — comes from monitors.lua, which reads the saved layout and
-- archangel's state files. archangel re-runs the same file live, so a reload lands on the
-- exact state archangel last set instead of resetting it.
dofile(os.getenv("HOME") .. "/.config/hypr/monitors.lua")

-- archangel (repo: archangel/) is started for every host from base.lua. Here it is also
-- the dock/undock watcher (eDP-2 off while the keyboard sits on it) and the
-- target of the brightness binds. Logs to ~/.local/state/archangel/log.
