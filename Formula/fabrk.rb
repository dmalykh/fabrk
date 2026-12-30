class Fabrk < Formula
  desc "Poll sources, check conditions and run commands, configured in HCL"
  homepage "https://github.com/dmalykh/fabrk"
  url "https://github.com/dmalykh/fabrk.git",
      using:    :git,
      tag:      "v0.10.0",
      revision: "a5df40c0dafd309f105e8c2bb14b2bc2071f68d6"
  license "MIT"
  head "https://github.com/dmalykh/fabrk.git", using: :git, branch: "main"

  depends_on "go" => :build

  def install
    ldflags = "-s -w"
    ldflags += " -X main.version=v#{version}" unless build.head?
    system "go", "build", *std_go_args(ldflags:), "./cmd/fabrk"
  end

  test do
    (testpath/"fabrk.hcl").write <<~'HCL'
      identity "me" {}
      source "items" {
        id       = item.id
        identity = identity.me
        every    = "1m"
        command  = "echo '[{\"id\":\"a\"}]'"
      }
      rule "work" {
        source   = source.items
        identity = identity.me
        workdir  = "."
        run      = "true"
      }
    HCL
    assert_match "1 run would start", shell_output("#{bin}/fabrk plan #{testpath}")
  end
end
