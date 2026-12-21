// Reads a desired state (fwcheck.yaml) into plain data with the line of every entry, for showing it on the page.
// It does not validate: fwcheck validate does that, and the example of the guide is checked by fwcheck itself
// (TestSiteExample in ../site_example_test.go).
import { LineCounter, isMap, isPair, isScalar, isSeq, parseDocument, type Node } from 'yaml';

export type Network = { name: string; vlan: number; zone: string; line: number };
export type Device = { name: string; addresses: string[]; line: number };
export type Expectation = {
  from: string[];
  to: string[];
  ports: string[];
  allow: boolean;
  why?: string;
  line: number;
};
export type Desired = { ports: string[]; networks: Network[]; devices: Device[]; expect: Expectation[] };

const text = (v: unknown): string => (typeof v === 'string' || typeof v === 'number' ? String(v) : JSON.stringify(v));
const list = (v: unknown): string[] => (Array.isArray(v) ? v.map(text) : v === undefined ? [] : [text(v)]);

export function readDesired(text: string): Desired {
  const lineCounter = new LineCounter();
  const doc = parseDocument(text, { lineCounter });
  if (doc.errors.length > 0) throw new Error(`invalid YAML: ${doc.errors[0]!.message}`);
  const lineOf = (node: Node | null | undefined) => (node?.range ? lineCounter.linePos(node.range[0]).line : 0);
  const root = doc.contents;
  if (!isMap(root)) throw new Error('a desired state is a mapping');

  const js = doc.toJS() as { ports?: unknown };
  const desired: Desired = { ports: list(js.ports), networks: [], devices: [], expect: [] };
  for (const pair of root.items) {
    if (!isPair(pair) || !isScalar(pair.key)) continue;
    const value = pair.value as Node | null;
    if (pair.key.value === 'networks' && isMap(value))
      for (const n of value.items) {
        const v = (n.value as Node).toJSON() as { vlan: number; zone: string };
        desired.networks.push({
          name: String((n.key as Node).toJSON()),
          vlan: v.vlan,
          zone: v.zone,
          line: lineOf(n.key as Node),
        });
      }
    if (pair.key.value === 'devices' && isMap(value))
      for (const d of value.items)
        desired.devices.push({
          name: String((d.key as Node).toJSON()),
          addresses: list((d.value as Node).toJSON()),
          line: lineOf(d.key as Node),
        });
    if (pair.key.value === 'expect' && isSeq(value))
      for (const item of value.items) {
        const e = (item as Node).toJSON() as Record<string, unknown>;
        desired.expect.push({
          from: list(e.from),
          to: list(e.to),
          ports: list(e.ports),
          allow: e.allow === true,
          ...(typeof e.why === 'string' ? { why: e.why } : {}),
          line: lineOf(item as Node),
        });
      }
  }
  return desired;
}
