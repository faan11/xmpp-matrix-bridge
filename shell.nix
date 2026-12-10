# Development shell with the C compiler cgo needs: nix-shell, then ./build.sh
{ pkgs ? import <nixpkgs> { } }:
pkgs.mkShell {
  packages = [ pkgs.go pkgs.gcc ];
}
