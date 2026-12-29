// The configuration reference and the command list of the guide. reference.test.ts compares both with the Go code
// (../config.go, ../commands.go): a variable or command that is added, removed or renamed there fails the gate
// until the guide is updated.

export type EnvVar = {
  name: string;
  command: 'all' | 'export' | 'export, draft, netns' | 'netns, run' | 'run';
  default?: string;
  required?: boolean;
  description: string;
};

export const ENV_VARS: EnvVar[] = [
  {
    name: 'FWCHECK_CONFIG',
    command: 'all',
    default: '/etc/fwcheck/fwcheck.env',
    description:
      'The configuration file: every other variable not set in the environment is read from here, one FWCHECK_NAME=value per line. fwcheck config writes it.',
  },
  {
    name: 'FWCHECK_UNIFI_URL',
    command: 'export',
    required: true,
    description: 'URL of the UniFi console, https only, e.g. https://10.0.1.1. A path prefix is kept.',
  },
  {
    name: 'FWCHECK_UNIFI_API_KEY',
    command: 'export',
    required: true,
    description: 'API key of the Network Integration API, created by a view-only user. Sent as X-API-KEY header.',
  },
  {
    name: 'FWCHECK_UNIFI_CERT_FINGERPRINT',
    command: 'export',
    description:
      'SHA-256 fingerprint of the console certificate to trust (64 hex digits, colons allowed). Needed for the factory self-signed certificate; fwcheck config unifi asks and saves it.',
  },
  {
    name: 'FWCHECK_UNIFI_SITE',
    command: 'export',
    default: 'default',
    description: 'Site ID, internal reference (the short name in UniFi URLs) or name.',
  },
  {
    name: 'FWCHECK_UNIFI_TIMEOUT',
    command: 'export',
    default: '30s',
    description: 'Timeout per API request, a Go duration like 30s or 1m.',
  },
  {
    name: 'FWCHECK_EXPORT_DIR',
    command: 'export, draft, netns',
    default: 'export',
    description: 'Directory the snapshots are written to; draft and netns read the newest one from here.',
  },
  {
    name: 'FWCHECK_NETNS_PREFIX',
    command: 'netns, run',
    default: 'fwcheck-vlan',
    description: 'Prefix of the network namespace per VLAN: fwcheck-vlan + 30 = fwcheck-vlan30.',
  },
  {
    name: 'FWCHECK_INTERNET_HOST',
    command: 'run',
    description:
      'Host for the tests to internet; fwcheck config internet suggests fwcheck.larmic.de. Unset or off skips them: by default nothing is sent to third parties. Resolved once, on the checker itself.',
  },
  {
    name: 'FWCHECK_INTERNET_PORTS',
    command: 'run',
    default: 'web',
    description:
      'web: test the internet on tcp/80 and tcp/443 only, the ports every web server answers; other ports are skipped. all: every port, only for a host of your own that refuses closed ports, since a port it silently drops makes an allow test fail.',
  },
  {
    name: 'FWCHECK_RUN_TIMEOUT',
    command: 'run',
    default: '3s',
    description: 'Timeout per connection attempt. A blocked test waits this long, so keep it short.',
  },
  {
    name: 'FWCHECK_RUN_PARALLEL',
    command: 'run',
    default: '16',
    description: 'Connection attempts at the same time, 1 to 256. Lower it if an IPS reacts to the checker.',
  },
  {
    name: 'FWCHECK_RUN_RETRY_DELAY',
    command: 'run',
    default: '10m',
    description:
      'Wait before the allow tests that failed run once more, up to 30m; off for no retry. Only the timer retries, a run at a terminal does not. A failed block test is never retried: that is a leak.',
  },
  {
    name: 'FWCHECK_MQTT_URL',
    command: 'run',
    description:
      'MQTT broker for Home Assistant: mqtt://host (port 1883) or mqtts://host (port 8883). Unset reports nothing.',
  },
  {
    name: 'FWCHECK_MQTT_USERNAME',
    command: 'run',
    description: 'User name at the MQTT broker.',
  },
  {
    name: 'FWCHECK_MQTT_PASSWORD',
    command: 'run',
    description:
      'Password at the MQTT broker. Kept in the configuration file, which only root and your group can read.',
  },
  {
    name: 'FWCHECK_MQTT_TOPIC',
    command: 'run',
    default: 'fwcheck',
    description: 'Base topic: the result goes to <topic>/state. It also names the device in Home Assistant.',
  },
  {
    name: 'FWCHECK_MQTT_REPORT',
    command: 'run',
    description:
      'on: report this run to the MQTT broker. The systemd unit of the guide sets it, so a run by hand does not report.',
  },
];

export type Command = { name: string; args?: string; summary: string };

export const COMMANDS: Command[] = [
  {
    name: 'config',
    args: '[show | unifi | internet | mqtt | set NAME VALUE | unset NAME]',
    summary: 'Shows or changes the configuration file; unifi, internet and mqtt ask, test and save.',
  },
  { name: 'export', summary: 'Reads the firewall of the console and writes it as a dated JSON snapshot.' },
  { name: 'draft', summary: 'Derives a desired state (YAML) from the newest snapshot. Offline.' },
  { name: 'validate', args: '[file]', summary: 'Checks a desired state and reports problems as file:line.' },
  { name: 'plan', args: '[file]', summary: 'Shows every test the desired state results in. A dry run.' },
  {
    name: 'netns',
    args: '[file]',
    summary:
      'Writes install-netns.sh: the network namespaces of the desired state for this checker, to review and run.',
  },
  { name: 'run', args: '[file]', summary: 'Runs every test once on the checker. Exit code 1 if one failed.' },
  { name: 'version', summary: 'Prints the version.' },
  { name: 'help', args: '[command]', summary: 'Shows the help, or the help of one command.' },
];
