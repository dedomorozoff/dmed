class Dmed < Formula
  desc "Terminal code editor with AI agents"
  homepage "https://github.com/dedomorozoff/dmed"
  license "BSD-3-Clause"
  version "0.12.0"

  on_macos do
    if Hardware::CPU.intel?
      url "https://github.com/dedomorozoff/dmed/releases/download/v0.12.0/dmed-darwin-amd64"
      sha256 "58666c6a9fcd8fe2c53dde796d66f1b00b8a160b984b7e426092213c4ffb1d4b"
    else
      url "https://github.com/dedomorozoff/dmed/releases/download/v0.12.0/dmed-darwin-arm64"
      sha256 "1f2ca4770e2676ab4ad5beff521a946e4f438730b37fc96a1988c192b54d8f68"
    end
  end

  on_linux do
    if Hardware::CPU.intel?
      url "https://github.com/dedomorozoff/dmed/releases/download/v0.12.0/dmed-linux-amd64"
      sha256 "5ab9088909dcb98e8c3a0eb83a06b38ba100e559ee5598f0aa44ecb9251fa95e"
    else
      url "https://github.com/dedomorozoff/dmed/releases/download/v0.12.0/dmed-linux-arm64"
      sha256 "64050d782a554a2e2956db0202a8abb9984c66793da18015299bb5daca731bbf"
    end
  end

  def install
    os = OS.mac? ? "darwin" : "linux"
    arch = Hardware::CPU.arm? ? "arm64" : "amd64"
    bin.install "dmed-#{os}-#{arch}" => "dmed"
  end

  test do
    assert_match "dmed #{version}", shell_output("#{bin}/dmed --version")
  end
end
