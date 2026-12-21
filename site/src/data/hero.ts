// The three lanes of the picture at the top of the guide, sorted by VLAN. They are taken from the example network:
// hero.test.ts checks every VLAN, expectation and outcome against fwcheck.yaml, the plan and the run of the example.
// One liberty: the run of the example skips the internet (FWCHECK_INTERNET_HOST is not set); the picture shows the
// test as it goes with a host configured.
import type { Lane } from '../lib/hero.ts';

export const HERO_LANES: readonly [Lane, Lane, Lane] = [
  { from: 'Home', to: 'Guest', vlan: 10, expect: 'block', got: 'stopped', target: 'guest' },
  { from: 'Smart Home', to: 'Home', vlan: 30, expect: 'block', got: 'through', target: 'house' },
  { from: 'Guest', to: 'internet', vlan: 50, expect: 'allow', got: 'through', target: 'globe' },
];

/** What the picture says, for screen readers (its <title>) */
export const HERO_DESCRIPTION =
  'A Linux machine, for example a Raspberry Pi, sends three test connections, each from its own VLAN, through the ' +
  'firewall of the UniFi gateway. Home (VLAN 10) to Guest should be blocked and is stopped: ok. Smart Home (VLAN 30) ' +
  'to Home should be blocked but gets through: FAIL. Guest (VLAN 50) to the internet should be allowed and passes: ok.';
