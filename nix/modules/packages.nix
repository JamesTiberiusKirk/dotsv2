{ pkgs, ... }:
let
  # Not in nixpkgs, packaged in ../pkgs.
  apple-hyprcursor = pkgs.callPackage ../pkgs/apple-hyprcursor.nix { };
  gruvbox-material-gtk-theme = pkgs.callPackage ../pkgs/gruvbox-material-gtk.nix { };
  fillstruct = pkgs.callPackage ../pkgs/fillstruct.nix { };
in
{
  # Everything from `pacman -Qqen` and `pacman -Qqem` on binstar that makes
  # sense on NixOS, plus what .config/hypr, .config/quickshell, .scripts,
  # .zshrc and .profile call.
  #
  # Not here on purpose (listed in the migration report): Arch-only tools
  # (yay, pacman helpers, runit, limine, base-devel), Zenbook/Intel only
  # (intel drivers, asus rules, cs35l41), howdy, displaylink, and a few
  # packages with no nixpkgs equivalent (vertex-themes, raw-thumbnailer,
  # gtk-engine-murrine, qt6-qmlls-helpplugin, kservice5).
  # Own tools (gtmux, hamr, stkr, workspacer, impala-go, archangel,
  # dots-link) come from `go install`, see the report.
  environment.systemPackages = with pkgs; [
    # shell and base tools
    keyd zsh git gh go gcc gnumake pkg-config nodejs python3 lua5_1 luarocks
    bat bc fzf jq ripgrep tree tmux htop btop fastfetch rsync curl wget unzip p7zip
    file strace usbutils pciutils evtest powertop iw acpi
    fd yq-go zip lsof psmisc nettools openssl traceroute ethtool
    neovim vim sqlite litecli pgcli lazygit lazydocker docker-compose
    docker-buildx tig tree-sitter ueberzugpp shellcheck man-db
    bind netcat-gnu openresolv cifs-utils btrfs-progs compsize dosfstools mtools
    cdrtools dtc gperf ccache graphicsmagick graphviz qrencode qrcodegen
    espeak-ng libinput fblog hey httpie rclone streamlink ydotool logiops
    ddccontrol libnotify mkdocs python3Packages.mkdocs-material
    python3Packages.pymdown-extensions python3Packages.sqlparse
    python3Packages.virtualenv python3Packages.pip pgformatter
    postgresql wkhtmltopdf
    # wayland desktop pieces the dots call
    quickshell awww matugen hyprlock hypridle hyprsunset hyprpaper hyprshade
    hyprland-autoname-workspaces nwg-displays wayfreeze
    swaybg waybar wofi
    grim slurp satty wl-clipboard wl-screenrec zenity
    lm_sensors mesa-demos xinput
    playerctl brightnessctl ddcutil pulseaudio pavucontrol pasystray
    pipewire.jack imagemagick tesseract ffmpeg mpv imv nautilus glib xdg-utils
    gvfs raylib networkmanagerapplet blueman solaar impala
    xfce4-settings xfconf
    # terminals
    wezterm alacritty
    # theming: cursor, icons, GTK, Qt
    apple-hyprcursor apple-cursor
    adwaita-icon-theme adwaita-icon-theme-legacy hicolor-icon-theme adwaita-fonts
    gruvbox-gtk-theme gruvbox-material-gtk-theme materia-theme
    kdePackages.qt6ct libsForQt5.qt5ct lxappearance seahorse
    libsForQt5.qtstyleplugin-kvantum kdePackages.qtstyleplugin-kvantum
    kdePackages.qtconnectivity kdePackages.qtlanguageserver kdePackages.qttools
    # apps
    (brave.override { commandLineArgs = "--ozone-platform=wayland"; }) discord vesktop vencord telegram-desktop spotify-player
    opencloud-desktop librepods transmission_4-gtk bitwarden-cli
    orca-slicer freecad remmina freerdp mumble xournalpp rnote
    zathura neovide rquickshare zmk-studio agent-browser playwright
    # languages and build tools
    rustc cargo clippy rustfmt rust-analyzer
    bun dotnet-sdk ruby uv cmake ninja
    flutter jdk21 android-tools
    pkgsCross.mingw-msvcrt-x86_64.buildPackages.gcc
    typst pandoc tailwindcss-language-server
    (texlive.withPackages (ps: with ps; [
      scheme-basic collection-binextra collection-fontsrecommended
      collection-latex collection-latexextra
    ]))
    # Go tools that live in ~/go/bin on binstar
    gopls delve golangci-lint gotools go-tools templ errcheck gotags
    govulncheck gomodifytags gitleaks godef revive impl iferr asmfmt fillstruct
    # AI tools
    claude-code opencode codex
    # cluster, tunnels, payments
    kubernetes-helm minikube cloudflared ngrok stripe-cli act
    # windows apps
    wineWow64Packages.stable appimage-run
  ];
  fonts.packages = with pkgs; [
    nerd-fonts.arimo
    nerd-fonts.hack
    nerd-fonts.symbols-only
    material-symbols
    font-awesome
    source-code-pro
    noto-fonts
    noto-fonts-cjk-sans
    noto-fonts-color-emoji
  ];
}
