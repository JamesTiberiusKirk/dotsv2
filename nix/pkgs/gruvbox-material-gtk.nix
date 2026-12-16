# Gruvbox Material GTK themes (AUR gruvbox-material-gtk-theme-git).
{ lib, stdenvNoCC, fetchFromGitHub }:
stdenvNoCC.mkDerivation {
  pname = "gruvbox-material-gtk-theme";
  version = "r25.bb306ae97";
  src = fetchFromGitHub {
    owner = "sainnhe";
    repo = "gruvbox-material-gtk";
    rev = "bb306ae972273cbfcbf78f8b772662e8b0678d82";
    hash = "sha256-F3jVvibeov/3ZlIu+m0SmNsX6l1UwunTFKy+CnAOwok=";
  };
  dontBuild = true;
  installPhase = ''
    mkdir -p $out/share/themes
    cp -a themes/* $out/share/themes/
  '';
  meta = {
    description = "Gruvbox Material theme for GTK";
    homepage = "https://github.com/sainnhe/gruvbox-material-gtk";
    license = lib.licenses.gpl3Only;
    platforms = lib.platforms.linux;
  };
}
