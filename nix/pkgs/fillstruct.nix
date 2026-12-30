# fillstruct from reftools, not in nixpkgs.
{ lib, buildGoModule, fetchFromGitHub }:
buildGoModule {
  pname = "fillstruct";
  version = "unstable-2026-12-16";
  src = fetchFromGitHub {
    owner = "davidrjenni";
    repo = "reftools";
    rev = "34b10582faa4220d684a595b3e1237f244707e23";
    hash = "sha256-nxnJzbFViU8O+Yw1+7GhsrhBiQC7WhsK3rcwMAZDTmM=";
  };
  vendorHash = null; # the repo vendors its deps
  doCheck = false; # old tests panic on current Go
  subPackages = [ "cmd/fillstruct" ];
  meta = {
    description = "Fill Go struct literals with default values";
    homepage = "https://github.com/davidrjenni/reftools";
    license = lib.licenses.bsd3;
    mainProgram = "fillstruct";
  };
}
