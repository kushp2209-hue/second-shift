cask "second-shift" do
  version :latest
  sha256 :no_check

  url "https://github.com/kushp2209-hue/second-shift/releases/latest/download/second-shift-macos.dmg"
  name "Second Shift"
  desc "Keeps your Mac awake with the lid closed while AI agents work"
  homepage "https://kushp2209-hue.github.io/second-shift/"

  depends_on macos: ">= :ventura"

  app "Second Shift.app"

  uninstall launchctl: "app.secondshift.SecondShift",
            quit:      "app.secondshift.SecondShift"

  zap trash: [
    "~/Library/Application Support/Second Shift",
    "~/Library/LaunchAgents/app.secondshift.SecondShift.plist",
  ]

  caveats <<~EOS
    Before removing Second Shift, choose More > Uninstall in its menu so it
    puts normal sleep back and removes its Claude Code hooks.
  EOS
end
