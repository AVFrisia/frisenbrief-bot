{
  description = "Frisenbrief-Bot: converts mail attachments to LaTeX and forwards the results by mail";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      # The daemon and its NixOS module target Linux; release binaries
      # for other platforms come from GoReleaser.
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      forAllSystems = nixpkgs.lib.genAttrs systems;

      # The converters the daemon shells out to (see AGENTS.md): they
      # have to be on the service's PATH, and the check below runs all
      # of them from exactly that PATH.
      converters = p: [
        p.pandoc
        p.antiword
        p."poppler-utils" # pdftotext
      ];
    in
    {
      packages = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        rec {
          frisenbrief-bot = pkgs.callPackage ./nix/package.nix {
            version =
              if self ? shortRev then
                self.shortRev
              else if self ? dirtyShortRev then
                self.dirtyShortRev
              else
                "dev";
          };
          default = frisenbrief-bot;
        }
      );

      nixosModules.default = { pkgs, lib, ... }: {
        imports = [ ./nixos/frisenbrief-bot.nix ];
        # The package comes from this flake's pinned nixpkgs, not from
        # the host's channel: the Go toolchain then matches what CI
        # tests. Users can still override the option.
        services.frisenbrief-bot.package =
          lib.mkDefault self.packages.${pkgs.stdenv.hostPlatform.system}.frisenbrief-bot;
      };

      # super-linter v5 lints changed .nix files with nixpkgs-fmt, so
      # `nix fmt` produces exactly what CI expects.
      formatter = forAllSystems (system: nixpkgs.legacyPackages.${system}.nixpkgs-fmt);

      devShells = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell {
            packages = with pkgs; [
              go
              nixpkgs-fmt
            ] ++ converters pkgs;
          };
        }
      );

      checks = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          # The daemon shells out to three external tools; run them from
          # exactly the PATH the service gets, so a broken converter
          # wrapper or similar is caught before it hits production.
          converters = pkgs.runCommand "frisenbrief-bot-converters" { } ''
            set -euo pipefail
            export PATH="${pkgs.lib.makeBinPath (converters pkgs)}:$PATH"
            # No `grep -q` here on purpose: -q exits at the first match and
            # closes its stdin, so a producer still writing dies of SIGPIPE
            # and `pipefail` turns that into an intermittent check failure
            # (exit 141). Plain grep reads the whole stream and cannot race.
            pandoc --version >/dev/null
            antiword 2>&1 | grep -i antiword >/dev/null
            pdftotext -v 2>&1 | grep pdftotext >/dev/null
            touch "$out"
          '';

          # Evaluates the module against a small configuration and
          # asserts the generated unit looks right.
          nixos-module =
            let
              probe = nixpkgs.lib.nixosSystem {
                inherit system;
                modules = [
                  self.nixosModules.default
                  {
                    services.frisenbrief-bot = {
                      enable = true;
                      environmentFile = "/run/secrets/frisenbrief-bot.env";
                      host = "mail.example.org";
                      email = "bot@avfrisia.de";
                      name = "Frisenbrief-Bot";
                      recipient = "redaktion@avfrisia.de";
                      bodyMinWords = 120;
                      llmEndpoint = "https://llm.example.org/v1";
                      llmModel = "test-model";
                      llmPrompt = "Fix spelling.";
                      llmReasoningEffort = "low";
                      llmMaxTokens = 4096;
                      folders = [ "INBOX" "Frisenbrief" ];
                      interval = "90s";
                      smtpPort = 465;
                    };
                  }
                ];
              };
            in
            pkgs.runCommand "frisenbrief-bot-nixos-module"
              {
                unit = "${probe.config.systemd.units."frisenbrief-bot.service".unit}/frisenbrief-bot.service";
              }
              ''
                set -euo pipefail
                grep -q 'ExecStart=.*daemon' "$unit"
                grep -q 'ExecStart=.*--host=mail.example.org' "$unit"
                grep -q 'ExecStart=.*--name=Frisenbrief-Bot' "$unit"
                grep -q 'ExecStart=.*--recipient=redaktion@avfrisia.de' "$unit"
                grep -q 'ExecStart=.*--body-min-words=120' "$unit"
                grep -q 'ExecStart=.*--llm-endpoint=https://llm.example.org/v1' "$unit"
                grep -q 'ExecStart=.*--llm-model=test-model' "$unit"
                grep -q 'ExecStart=.*--llm-prompt=Fix' "$unit"
                grep -q 'ExecStart=.*--llm-reasoning-effort=low' "$unit"
                grep -q 'ExecStart=.*--llm-max-tokens=4096' "$unit"
                grep -q 'ExecStart=.*--folders=INBOX,Frisenbrief' "$unit"
                grep -q 'ExecStart=.*--interval=90s' "$unit"
                grep -q 'ExecStart=.*--smtp-port=465' "$unit"
                grep -q 'EnvironmentFile=/run/secrets/frisenbrief-bot.env' "$unit"
                grep -q 'DynamicUser=true' "$unit"
                grep -q 'StateDirectory=frisenbrief-bot' "$unit"
                grep -q 'ProtectSystem=strict' "$unit"
                grep -q 'pandoc' "$unit"
                touch "$out"
              '';
        }
      );
    };
}
