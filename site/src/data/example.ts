// The one made-up example network of the guide. Every view on the page (the UniFi zone matrix, the YAML, the plan,
// the run) is drawn from this module and from the files in src/example: a hand-made snapshot in the format of
// fwcheck export, and what fwcheck itself makes of it in ../site_example_test.go (draft, validate, plan, run).
// example.test.ts checks that the matrix and policies below agree with the snapshot and with the YAML.
// Nothing here describes a real network: names are invented, addresses are from 10.0.0.0/8.
import draftText from '../example/fwcheck.draft.yaml?raw';
import desiredText from '../example/fwcheck.yaml?raw';
import installNetnsText from '../example/install-netns.sh?raw';
import netnsText from '../example/netns.txt?raw';
import planText from '../example/plan.txt?raw';
import runText from '../example/run.txt?raw';
import validateText from '../example/validate.txt?raw';
import validateErrorText from '../example/validate-error.txt?raw';
import { readDesired } from '../lib/desired.ts';
import { diffLines } from '../lib/diff.ts';
import { runPerCell, testsPerCell, zoning } from '../lib/matrix.ts';
import { readPlan, readRun } from '../lib/output.ts';

/** Zones in the order the matrix shows them (UniFi's built-in zones first; the VPN zone has no network and is left out) */
export const ZONES = ['Internal', 'External', 'Gateway', 'Hotspot', 'IoT', 'Management'] as const;
export type Zone = (typeof ZONES)[number];

/** What a cell of the UniFi zone matrix says: Allow All, Allow Return (answers only), Block All, or nothing */
export type Action = 'allow' | 'return' | 'block' | 'none';
export const ACTION_LABEL: Record<Action, string> = {
  allow: 'Allow All',
  return: 'Allow Return',
  block: 'Block All',
  none: '-',
};

/** The zone matrix as UniFi shows it: rows are sources, columns destinations */
export const MATRIX: Record<Zone, Record<Zone, Action>> = {
  Internal: {
    Internal: 'allow',
    External: 'allow',
    Gateway: 'allow',
    Hotspot: 'block',
    IoT: 'allow',
    Management: 'allow',
  },
  External: {
    Internal: 'return',
    External: 'allow',
    Gateway: 'block',
    Hotspot: 'return',
    IoT: 'return',
    Management: 'return',
  },
  Gateway: {
    Internal: 'allow',
    External: 'allow',
    Gateway: 'none',
    Hotspot: 'allow',
    IoT: 'allow',
    Management: 'allow',
  },
  Hotspot: {
    Internal: 'block',
    External: 'allow',
    Gateway: 'block',
    Hotspot: 'allow',
    IoT: 'block',
    Management: 'block',
  },
  IoT: {
    Internal: 'return',
    External: 'allow',
    Gateway: 'block',
    Hotspot: 'block',
    IoT: 'allow',
    Management: 'return',
  },
  Management: {
    Internal: 'allow',
    External: 'allow',
    Gateway: 'allow',
    Hotspot: 'block',
    IoT: 'allow',
    Management: 'allow',
  },
};

/** Own policies, the exceptions UniFi lists below the matrix */
export type Policy = {
  name: string;
  action: 'Allow' | 'Block';
  protocol: string;
  srcZone: Zone;
  src: string;
  dstZone: Zone;
  dst: string;
  dstPort: string;
};
export const POLICIES: Policy[] = [
  {
    name: 'TV to NAS',
    action: 'Allow',
    protocol: 'TCP',
    srcZone: 'IoT',
    src: 'Media',
    dstZone: 'Internal',
    dst: '10.0.10.20',
    dstPort: '32400',
  },
  {
    name: 'IoT DNS',
    action: 'Allow',
    protocol: 'TCP/UDP',
    srcZone: 'IoT',
    src: 'Any',
    dstZone: 'Gateway',
    dst: 'Any',
    dstPort: '53',
  },
  {
    name: 'Guest DNS',
    action: 'Allow',
    protocol: 'TCP/UDP',
    srcZone: 'Hotspot',
    src: 'Any',
    dstZone: 'Gateway',
    dst: 'Any',
    dstPort: '53',
  },
];

/** Subnets of the networks: the gateway is .1, the checker .5, DHCP hands out .100-.254 */
export const SUBNET: Record<string, string> = {
  Home: '10.0.10.0/24',
  Guest: '10.0.50.0/24',
  'Smart Home': '10.0.30.0/24',
  Media: '10.0.31.0/24',
  Management: '10.0.1.0/24',
};
export const hostIn = (network: string, host: number) => (SUBNET[network] ?? '').replace(/\.0\/24$/, `.${host}`);
export const CHECKER_HOST = 5;
export const GATEWAY_HOST = 1;
/** The checker's untagged (native) network; the others reach it tagged */
export const NATIVE_NETWORK = 'Management';
/** The snapshot of the example: what fwcheck export writes */
export const SNAPSHOT_DIR = 'export/2026-12-20T140405Z';
export const SNAPSHOT_FILES = [
  { name: 'snapshot.json', what: 'when, which console, Network version, site, counts' },
  { name: 'zones.json', what: 'the zones and their networks' },
  { name: 'policies.json', what: 'every policy, also the built-in ones behind the matrix' },
  { name: 'traffic-matching-lists.json', what: 'port and address lists' },
  { name: 'networks.json', what: 'networks with VLAN and zone' },
  { name: 'clients.json', what: 'connected clients, to name devices' },
  { name: 'devices.json', what: 'UniFi devices: switches and access points to test' },
];
/** The random port of the example run (fixed in ../site_example_test.go) */
export const RANDOM_PORT = 41237;

export const TEXT = {
  draft: draftText,
  desired: desiredText,
  plan: planText,
  run: runText,
  validate: validateText,
  validateError: validateErrorText,
  netns: netnsText,
  installNetns: installNetnsText,
};

export const desired = readDesired(desiredText);
export const draft = readDesired(draftText);
export const plan = readPlan(planText);
export const run = readRun(runText);
export const review = diffLines(draftText, desiredText);

/** The zone of a device: the network whose subnet holds its first address */
export function deviceZone(name: string): string | undefined {
  const address = desired.devices.find((d) => d.name === name)?.addresses[0] ?? '';
  const network = desired.networks.find((n) => hostIn(n.name, 0).replace(/\.0$/, '.') === address.replace(/\d+$/, ''));
  return network?.zone;
}

export const ZONING = zoning(desired, deviceZone, 'Gateway', 'External');
export const TESTS = testsPerCell(plan.rows, ZONING);
export const RESULTS = runPerCell(run.rows, ZONING);
export const cellKey = (from: string, to: string) => `${from} → ${to}`;

/** Zones with at least one network of the desired state: only these can be a source of tests */
export const zonesWithNetworks = (): Zone[] => ZONES.filter((z) => desired.networks.some((n) => n.zone === z));
