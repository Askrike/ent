{ lib, stdenv, buildGoModule, go_1_27, fetchurl, installShellFiles, version }:

let
  goWithSecurityFixes = go_1_27.overrideAttrs (old: rec {
    version = "1.27.5";
    src = fetchurl {
      url = "https://go.dev/dl/go${version}.src.tar.gz";
      hash = "sha256-cri6xmlmaxpycG8HA7q/iTbzFhg6/UzcR5rbKlmzR3k=";
    };
  });
  goToBuildWith = if lib.versionAtLeast go_1_27.version "1.27.5" then go_1_27 else goWithSecurityFixes;
  repo = ../..;
in
(buildGoModule.override { go = goToBuildWith; }) {
  pname = "ent";
  inherit version;

  src = lib.fileset.toSource {
    root = repo;
    fileset = lib.fileset.unions [
      (repo + "/go.mod")
      (repo + "/go.sum")
      (repo + "/cmd")
      (repo + "/extend")
      (repo + "/internal")
      (repo + "/skills")
    ];
  };

  vendorHash = "sha256-jJi7ddfcntUJl63rLDQKfRfA8Rg3f9G3cnkAS6VM144=";

  subPackages = [ "cmd/ent" ];
  env.CGO_ENABLED = 0;
  ldflags = [ "-s" "-w" "-X github.com/Askrike/ent/internal/version.Version=${version}" ];
  doCheck = false;

  nativeBuildInputs = [ installShellFiles ];
  postInstall = lib.optionalString (stdenv.buildPlatform.canExecute stdenv.hostPlatform) ''
    export HOME="$TMPDIR"
    installShellCompletion --cmd ent \
      --bash <("$out/bin/ent" completion bash) \
      --fish <("$out/bin/ent" completion fish) \
      --zsh <("$out/bin/ent" completion zsh)
  '';

  meta = {
    description = "CLI, control plane and worker for ent sandboxes";
    homepage = "https://github.com/Askrike/ent";
    license = lib.licenses.asl20;
    mainProgram = "ent";
  };
}
