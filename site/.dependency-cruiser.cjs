// Architecture gate (`npm run arch`): the layers of the site, checked by machine.
//   src/lib     generic building blocks (reading fwcheck files and outputs, the zone matrix logic); knows no content
//   src/data    the content of the guide: the example network and the reference tables; uses lib, knows no UI
//   components, layouts, pages: the UI, may use everything below
//   scripts     the post-build gates; pure logic plus thin runners
// dependency-cruiser does not read .astro files: ESLint checks the limits of components, layouts and browser scripts.
/** @type {import('dependency-cruiser').IConfiguration} */
module.exports = {
  forbidden: [
    {
      name: 'no-circular',
      severity: 'error',
      comment: 'Cycles make modules inseparable and the load order random.',
      from: {},
      to: { circular: true },
    },
    {
      name: 'lib-is-generic',
      severity: 'error',
      comment: 'src/lib is generic. Content comes in as parameters, not as imports.',
      from: { path: '^src/lib/' },
      to: { path: '^src/(data|example|components|layouts|pages)/' },
    },
    {
      name: 'data-knows-no-ui',
      severity: 'error',
      comment: 'Data does not depend on components, layouts or pages.',
      from: { path: '^src/data/' },
      to: { path: '^src/(components|layouts|pages)/' },
    },
    {
      name: 'lib-without-astro',
      severity: 'error',
      comment: 'src/lib stays plain TypeScript, testable without Astro.',
      from: { path: '^src/lib/' },
      to: { path: '^astro($|:|/)' },
    },
    {
      name: 'gates-stand-alone',
      severity: 'error',
      comment: 'The gate scripts check the built site; they do not depend on the code that builds it.',
      from: { path: '^scripts/' },
      to: { path: '^src/' },
    },
    {
      name: 'no-test-in-production',
      severity: 'error',
      comment: 'Tests are imported by tests only.',
      from: { pathNot: '\\.test\\.ts$' },
      to: { path: '\\.test\\.ts$' },
    },
    {
      name: 'not-to-unresolvable',
      severity: 'error',
      comment: 'Every import must resolve (Astro modules such as astro:content excepted).',
      from: {},
      to: { couldNotResolve: true, pathNot: '^astro:' },
    },
  ],
  options: {
    doNotFollow: { path: 'node_modules' },
    exclude: { path: '^(dist|\\.astro)/' },
    tsConfig: { fileName: 'tsconfig.json' },
    tsPreCompilationDeps: true,
    enhancedResolveOptions: { exportsFields: ['exports'], conditionNames: ['import', 'types', 'default'] },
  },
};
