# Nix package for the frisenbrief-bot binary.
#
# Built with buildGoModule from go.mod/go.sum. vendorHash pins the Go
# module cache contents — after a dependency bump, `nix build` fails and
# prints the hash to paste here.
{ lib
, buildGoModule
, version ? "dev"
,
}:

buildGoModule {
  pname = "frisenbrief-bot";
  inherit version;

  src = lib.cleanSource ../.;
  env.CGO_ENABLED = "0";

  # The Go tests need pandoc (docx fixtures) and run an SMTP server;
  # CI (.github/workflows/go.yml) covers them with the right setup.
  doCheck = false;

  vendorHash = "sha256-8rrs9EZMBJh/SQ3K8bghfSUwBLq5LkQofZ19GxCRNkI=";

  # --version reports the nix revision the package was built from.
  ldflags = [
    "-s"
    "-w"
    "-X github.com/AVFrisia/frisenbrief-bot/internal/cli.Version=${version}"
  ];

  meta = {
    description = "Converts mail attachments to LaTeX; as a daemon it watches an inbox and forwards the converted mail";
    homepage = "https://github.com/AVFrisia/frisenbrief-bot";
    license = lib.licenses.beerware;
    mainProgram = "frisenbrief-bot";
    platforms = lib.platforms.linux;
  };
}
