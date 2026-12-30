{ lib, buildGoModule }:
buildGoModule {
  pname = "networkd-watcher";
  version = "0-unstable";
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.fileFilter (
      file:
      file.hasExt "go"
      || builtins.elem file.name [
        "go.mod"
        "go.sum"
      ]
    ) ../.;
  };
  vendorHash = "sha256-nrdNoZVvKHBGr53wNLi5Qrw/papBp1ZFuVlre+VNSns=";
  meta = {
    mainProgram = "networkd-watcher";
    description = "Run hooks when systemd-networkd link state or addresses change";
    platforms = lib.platforms.linux;
  };
}
