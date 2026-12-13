{
  description = "Pinned host CLIs for agent-platform";

  # Not github:NixOS/nixpkgs: the channel tarball carries the same commit and needs no GitHub API.
  # Stable branch: security backports without version jumps. Bump with `nix flake update`.
  # https://nix.dev/manual/nix/latest/command-ref/new-cli/nix3-flake#flake-references
  inputs.nixpkgs.url = "https://channels.nixos.org/nixos-26.11/nixexprs.tar.xz";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f (import nixpkgs {
        inherit system;
        # Not allowUnfree: only claude-code is unfree, and anything else unfree should fail loudly.
        config.allowUnfreePredicate = pkg: nixpkgs.lib.getName pkg == "claude-code";
      }));

      kagentHashes = {
        x86_64-linux = { arch = "amd64"; hash = "sha256-8YgYKq9EXlcHq400WPOU+jD4dcwXhuxPEqMLn6Co138="; };
        aarch64-linux = { arch = "arm64"; hash = "sha256-puyYCQlM2rDz3m9mIwn2rM+mRcuNXuwVUUaWicc1ieU="; };
      };

      # Not from nixpkgs: it has no kagent. Not built from source: the release binary is what upstream tests.
      # https://github.com/kagent-dev/kagent/releases/tag/v1.0.1
      kagent = pkgs:
        let a = kagentHashes.${pkgs.stdenv.hostPlatform.system}; in
        pkgs.stdenvNoCC.mkDerivation {
          pname = "kagent";
          version = "1.0.1";
          src = pkgs.fetchurl {
            url = "https://github.com/kagent-dev/kagent/releases/download/v1.0.1/kagent-linux-${a.arch}";
            inherit (a) hash;
          };
          dontUnpack = true;
          installPhase = "install -Dm755 $src $out/bin/kagent";
        };

      tools = pkgs: pkgs.buildEnv {
        name = "agent-platform-tools";
        paths = with pkgs; [
          (kagent pkgs)
          kind
          kubectl
          kubernetes-helm
          jq
          gh
          git
          curl
          go
          # Not lean4: elan reads spec/lean-toolchain, so CI and the desktop build proofs with the same Lean.
          elan
          shellcheck
          claude-code
          # Not npm: nixpkgs pins it; `orchestrator codex-check` verifies this version's sandbox profile.
          codex
        ];
      };
    in
    {
      packages = forAll (pkgs: rec {
        kagent-cli = kagent pkgs;
        default = tools pkgs;
      });

      devShells = forAll (pkgs: {
        # Not cgo: this go defaults CGO_ENABLED=1, and mkShellNoCC has no C compiler.
        default = pkgs.mkShellNoCC { packages = [ (tools pkgs) ]; CGO_ENABLED = "0"; };
      });

      checks = forAll (pkgs: {
        tools = tools pkgs;
        # Not trusting the hash alone: a wrong binary under the right name would still pass it.
        kagent-version = pkgs.runCommand "kagent-version" { } ''
          ${kagent pkgs}/bin/kagent version | ${pkgs.jq}/bin/jq -e '.kagent_version == "1.0.1"' > $out
        '';
      });
    };
}
