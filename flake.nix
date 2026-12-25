{
  outputs = inputs: inputs.parts.lib.mkFlake { inherit inputs; } {
    systems = import inputs.systems;

    perSystem = { lib, pkgs, system, self', ... }:
      let
        staticcheck = pkgs.go-tools.override { buildGoModule = pkgs.buildGoLatestModule; };
        libghostty-vt = pkgs.libghostty-vt.overrideAttrs (finalAttrs: prev: {
          version = "1.1.0";
          src = pkgs.fetchFromGitHub {
            owner = "ghostty-org";
            repo = "ghostty";
            tag = "vt-${finalAttrs.version}";
            hash = "sha256-hRDIEARWdJJ46XNc8NIYT7jVFsB8dL/Vsye8zNywfoc=";
          };
          postPatch = prev.postPatch + ''
            sed -i -E '1!s#/(usr/)?bin/##g' src/build/libsystem_override.sh
          '';
        });
      in
      {
        _module.args = {
          lib = with inputs; builtins // nixpkgs.lib // parts.lib;
          pkgs = import inputs.nixpkgs {
            inherit system;
            overlays = [ inputs.gomod2nix.overlays.default ];
          };
        };

        packages.default = pkgs.buildGoApplication (lib.fix (finalAttrs: {
          __structuredAttrs = true;
          __darwinAllowLocalNetworking = true;
          pname = "trex";
          meta.mainProgram = finalAttrs.pname;
          version = lib.fileContents ./version.txt;
          src = lib.fileset.toSource {
            root = ./.;
            fileset = lib.fileset.unions [
              ./cmd
              ./internal
              ./go.mod
              ./go.sum
            ];
          };
          modules = ./gomod2nix.toml;
          go = pkgs.go_latest;
          subPackages = [ "cmd/trex" ];
          ldflags = [ "-s -X main.version=${finalAttrs.version}" ];
          nativeBuildInputs = with pkgs; [ installShellFiles pkg-config ];
          buildInputs = [ libghostty-vt ];
          postInstall = ''
            for shell in bash zsh fish; do
              installShellCompletion --cmd ${finalAttrs.pname} --''${shell} <("$out/bin/${finalAttrs.pname}" completion "$shell")
            done
          '';
        }));

        devShells.default = pkgs.mkShell {
          inputsFrom = [ self'.packages.default ];
          packages = with pkgs; [
            go_latest
            gomod2nix
            gopls
            staticcheck
            tmux.man
            tmux
          ];
        };

        formatter = pkgs.writeShellScriptBin "formatter" ''
          set -eoux pipefail

          pushd "$(${lib.getExe pkgs.git} rev-parse --show-toplevel)" > /dev/null

          export PATH="${lib.makeBinPath [ pkgs.go_latest pkgs.pkg-config pkgs.stdenv.cc ]}:$PATH"
          export PKG_CONFIG_PATH="${lib.getDev libghostty-vt}/lib/pkgconfig"

          ${lib.getExe pkgs.deno} fmt readme.md
          ${lib.getExe pkgs.nixpkgs-fmt} .

          go fix ./...
          go fmt ./...
          go mod tidy
          go test -race ./...
          go vet ./...
          ${lib.getExe' staticcheck "staticcheck"} ./...
          ${lib.getExe' pkgs.gomod2nix "gomod2nix"}

          popd
        '';
      };
  };

  inputs.nixpkgs.url = "github:nixos/nixpkgs/nixpkgs-unstable";
  inputs.systems.url = "github:nix-systems/default";
  inputs.parts.url = "github:hercules-ci/flake-parts";
  inputs.parts.inputs.nixpkgs-lib.follows = "nixpkgs";
  inputs.utils.url = "github:numtide/flake-utils";
  inputs.utils.inputs.systems.follows = "systems";
  inputs.gomod2nix.url = "github:nix-community/gomod2nix";
  inputs.gomod2nix.inputs.nixpkgs.follows = "nixpkgs";
  inputs.gomod2nix.inputs.flake-utils.follows = "utils";
}
