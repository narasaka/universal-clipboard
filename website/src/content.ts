export const home = import.meta.env.BASE_URL;
export const docs = home + 'docs/';
export const repo = 'https://github.com/narasaka/universal-clipboard';
export const linuxGuide = repo + '/blob/main/docs/ubuntu-fedora.md';
export const linuxInstall = 'curl -fsSL https://www.aurumsquared.com/uclip/install.sh | sh';
export const install = 'go install github.com/narasaka/universal-clipboard/cmd/uclip@latest';

export const commonCommands = [
  ['uclip status', 'Check service health, peers and sync counts'],
  ['uclip stop', 'Pause sync until you start it again or log in'],
  ['uclip start', 'Resume sync without pairing again'],
  ['uclip doctor', 'Check the clipboard backend and Tailscale'],
  ['uclip upgrade', 'Install the latest stable release'],
];
