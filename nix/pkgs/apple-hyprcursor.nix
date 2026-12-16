# macOS hyprcursor theme (AUR apple_hyprcursor 0.1), prebuilt release tarball.
{ lib, stdenvNoCC, fetchurl }:
stdenvNoCC.mkDerivation {
  pname = "apple-hyprcursor";
  version = "0.1";
  src = fetchurl {
    url = "https://github.com/6ooker/apple_hyprcursor/releases/download/0.1/macOS-hypr.tar.xz";
    sha256 = "5e8809b54c7341bab31ba122114a04774d6beb9673a991e6e12965ab580676e2";
  };
  sourceRoot = ".";
  dontBuild = true;
  installPhase = ''
    mkdir -p $out/share/icons
    cp -a macOS-hypr macOS-hypr_white $out/share/icons/
  '';
  meta = {
    description = "macOS cursors as a Hyprland hyprcursor theme";
    homepage = "https://github.com/6ooker/apple_hyprcursor";
    license = lib.licenses.gpl3Only;
    platforms = lib.platforms.linux;
  };
}
