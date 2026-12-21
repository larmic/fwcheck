// The kinds of content of the guide and their colours. Like on larmic.de, colours stand for topics and are used the
// same way everywhere (bars of cards and steps, the square of a category label); the text names the topic, never
// the colour. The materials are those of larmic.de (werkstatt.css, section 5).
export type Topic = 'unifi' | 'checker' | 'state' | 'test';
export type Material = 'wood' | 'metal' | 'crystal' | 'grass';

export const TOPICS: Record<Topic, { label: string; material: Material }> = {
  unifi: { label: 'UniFi', material: 'metal' }, // the gateway, its networks and its API
  checker: { label: 'The checker', material: 'wood' }, // the Linux box, its namespaces, fwcheck on it
  state: { label: 'Desired state', material: 'crystal' }, // fwcheck.yaml: draft, review, validate, plan
  test: { label: 'Tests', material: 'grass' }, // run and its results
};

/** The material class of a topic, e.g. "ws-mat-metal" */
export const matClass = (topic: Topic): string => `ws-mat-${TOPICS[topic].material}`;
