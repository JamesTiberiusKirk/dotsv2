-- legion — AMD + NVIDIA hybrid laptop, Arch/systemd.
-- NVIDIA env vars (proprietary driver >= 555). If you see invisible cursor on an
-- older driver, also add: hl.config({ cursor = { no_hardware_cursors = true } })
hl.env("LIBVA_DRIVER_NAME", "nvidia")
hl.env("__GLX_VENDOR_LIBRARY_NAME", "nvidia")
hl.env("__GL_GSYNC_ALLOWED", "1")
hl.env("__GL_VRR_ALLOWED", "0")
hl.env("NVD_BACKEND", "direct")
hl.env("ELECTRON_OZONE_PLATFORM_HINT", "auto")

-- Every screen rule comes from monitors.lua. The panel-left-of-two-screens
-- arrangement is this host's default there (archangel/monconf.go monDefaults,
-- mirrored in monitors-legacy.lua); arrange and `archangel mon save` to change it.
dofile(os.getenv("HOME") .. "/.config/hypr/monitors.lua")
