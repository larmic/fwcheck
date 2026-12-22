// Facts about the site and the project that several places need.
export const SITE = {
  title: 'fwcheck',
  url: 'https://fwcheck.larmic.de',
  description:
    'fwcheck tests a UniFi zone-based firewall from inside every VLAN and tells you when reality and your desired state drift apart. A setup guide from UniFi to the first test run.',
};

export const REPO = {
  url: 'https://github.com/larmic/fwcheck',
  issues: 'https://github.com/larmic/fwcheck/issues',
  releases: 'https://github.com/larmic/fwcheck/releases',
  latest: 'https://github.com/larmic/fwcheck/releases/latest/download',
  readme: 'https://github.com/larmic/fwcheck#build-it-yourself',
};

/** Legal pages of larmic.de, which also covers this subdomain; they are in German */
export const LEGAL = {
  imprint: 'https://larmic.de/impressum/',
  privacy: 'https://larmic.de/datenschutz/',
  home: 'https://larmic.de/',
};

/** The owner, as larmic.de shows him in its footer */
export const OWNER = {
  name: 'Lars Michaelis',
  role: 'Developer, architect, speaker and consultant',
};

/** Contact as on larmic.de: the address only ever reaches the HTML in pieces (MailLink.astro) */
export const CONTACT = {
  mail: 'mail@larmic.de',
  imprint: LEGAL.imprint, // without JavaScript the mail link leads here; the legal notice names the address
};

/** The profiles larmic.de links in its footer */
export const SOCIALS = [
  { name: 'GitHub', href: 'https://github.com/larmic' },
  { name: 'LinkedIn', href: 'https://www.linkedin.com/in/lars-michaelis-6778761b3/' },
  { name: 'YouTube', href: 'https://www.youtube.com/channel/UCuJB-Eqjil4ZTGCK2UeDl9g' },
  { name: 'Xing', href: 'https://www.xing.com/profile/Lars_Michaelis2/cv' },
];

/** The thin line above the header: whose site this belongs to */
export const SIDE_NOTE = { lead: 'A side project from', home: 'larmic.de', more: 'Free and open source on GitHub' };
