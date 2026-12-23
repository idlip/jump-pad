{
  description = "jump-pad dev environment";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/d407951447dcd00442e97087bf374aad70c04cea";
  };

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
    in
    {
      devShells = forAllSystems (system:
        let
          pkgs = import nixpkgs { inherit system; };

          # Prettier with the Go template plugin, for the page templates.
          prettierGoTemplate = pkgs.writeShellScriptBin "prettier-go-template" ''
            exec ${pkgs.prettier}/bin/prettier \
              --plugin ${pkgs.prettier-plugin-go-template}/lib/node_modules/prettier-plugin-go-template/lib/index.js \
              --parser go-template "$@"
          '';
        in
        {
          default = pkgs.mkShell {
            packages = with pkgs; [
              go gopls gotools gofumpt
              sqlite
              just
              prettier prettierGoTemplate treefmt
            ];

            shellHook = ''
              echo "jump-pad dev shell — go: $(go version)"
            '';
          };
        });

      packages = forAllSystems (system:
        let
          pkgs = import nixpkgs { inherit system; };

          # Dependencies: modernc.org/sqlite and golang.org/x/time. vendorHash changes with go.mod and go.sum.
          mkRelease = { goos, goarch }:
            pkgs.buildGoModule {
              pname = "jump-pad";
              version = "0.1.0";
              src = ./.;
              vendorHash = "sha256-gm6nBYo7+h0lupWEfUDq29/PC1InriKoDchqQvaOn14=";
              subPackages = [ "cmd/jump-pad" ];
              env = {
                GOOS = goos;
                GOARCH = goarch;
                CGO_ENABLED = "0";
              };

              meta = {
                description = "Minimal URL shortener and pastebin, one Go binary";
                license = pkgs.lib.licenses.mit;
                mainProgram = "jump-pad";
              };
            };
        in
        {
          default = pkgs.buildGoModule {
            pname = "jump-pad";
            version = "0.1.0";
            src = ./.;
            vendorHash = "sha256-gm6nBYo7+h0lupWEfUDq29/PC1InriKoDchqQvaOn14=";
            subPackages = [ "cmd/jump-pad" ];

            meta = {
              description = "Minimal URL shortener and pastebin, one Go binary";
              license = pkgs.lib.licenses.mit;
              mainProgram = "jump-pad";
            };
          };

          release-linux-amd64 = mkRelease { goos = "linux"; goarch = "amd64"; };
          release-linux-arm64 = mkRelease { goos = "linux"; goarch = "arm64"; };
          release-darwin-amd64 = mkRelease { goos = "darwin"; goarch = "amd64"; };
          release-darwin-arm64 = mkRelease { goos = "darwin"; goarch = "arm64"; };
          release-windows-amd64 = mkRelease { goos = "windows"; goarch = "amd64"; };
          release-windows-arm64 = mkRelease { goos = "windows"; goarch = "arm64"; };
        });

    };
}
