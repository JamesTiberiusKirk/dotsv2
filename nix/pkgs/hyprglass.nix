# hyprglass v1.3.0, the release pinned to Hyprland 0.57.2 in its hyprpm.toml.
{ lib, hyprland, hyprlandPlugins, wayland, wayland-scanner, pixman, libdrm, fetchFromGitHub }:
hyprlandPlugins.mkHyprlandPlugin {
  pluginName = "hyprglass";
  version = "1.3.0";

  src = fetchFromGitHub {
    owner = "hyprnux";
    repo = "hyprglass";
    rev = "v1.3.0";
    hash = "sha256-io8Tm/A4i+tY7ayospLF2LNRbu+k1BP/E/YE76xaXEs=";
  };

  nativeBuildInputs = [ wayland-scanner ];
  buildInputs = [ wayland pixman libdrm ];

  # the Makefile sets its own flags and wants a version string
  buildPhase = ''
    make CXX=g++ HYPRGLASS_VERSION=1.3.0
  '';
  installPhase = ''
    install -Dm755 hyprglass.so $out/lib/libhyprglass.so
  '';

  meta = {
    description = "Liquid glass effect for Hyprland";
    license = lib.licenses.bsd3;
    platforms = lib.platforms.linux;
  };
}
