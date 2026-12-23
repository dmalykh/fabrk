class Fabrk < Formula
  desc "Poll sources, check conditions and run commands, configured in HCL"
  homepage "https://github.com/dmalykh/fabrk"
  url "https://github.com/dmalykh/fabrk.git",
      using:    :git,
      tag:      "v0.1.1",
      revision: "ddf0a89f8ba2461f3c1f41244c8ed058ad487cbf"
  license "MIT"
  head "https://github.com/dmalykh/fabrk.git", using: :git, branch: "main"

  depends_on "go" => :build

  def install
    system "go", "build", *std_go_args(ldflags: "-s -w"), "./cmd/fabrk"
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
    assert_match "1 run would start", shell_output("#{bin}/fabrk dry #{testpath}")
  end
end
