import {build} from 'esbuild';
import postcss from 'postcss';
import {readFile, writeFile, mkdir} from 'node:fs/promises';
import {fileURLToPath} from 'node:url';

const directory = new URL('./', import.meta.url);
const output = new URL('./dist/', directory);
await mkdir(output, {recursive: true});
const license = await readFile(new URL('./node_modules/react/LICENSE', directory), 'utf8');
const banner = `/*! Actual Astryx 0.7.16 + React controls. Astryx and React: ${license.replaceAll('*/', '* /')} */`;
await build({
  absWorkingDir: fileURLToPath(directory),
  entryPoints: ['src/controls.jsx'],
  outfile: fileURLToPath(new URL('controls.js', output)),
  bundle: true,
  format: 'iife',
  platform: 'browser',
  target: ['chrome120'],
  jsx: 'automatic',
  minify: true,
  legalComments: 'inline',
  banner: {js: banner},
  define: {'process.env.NODE_ENV': '"production"'},
});

const files = ['@astryxdesign/core/src/reset.css', '@astryxdesign/core/dist/astryx.css',
  '@astryxdesign/theme-neutral/dist/theme.css'];
const globalRules = postcss.root();
const layerRules = new Map([['reset', []], ['astryx-base', []], ['astryx-theme', []]]);
for (const file of files) {
  const css = postcss.parse(await readFile(new URL('./node_modules/' + file, directory), 'utf8'));
  css.walkAtRules('layer', layer => {
    if (layer.nodes) layerRules.get(layer.params)?.push(...layer.nodes.map(node => node.clone()));
  });
}
const scopedRules = postcss.atRule({name: 'scope', params: '(.ax-management-controls)'});
for (const nodes of layerRules.values()) {
  for (const node of nodes) scopedRules.append(node);
}
scopedRules.walkAtRules(rule => {
  if (rule.name === 'property' || /keyframes$/.test(rule.name)) {
    globalRules.append(rule.clone());
    rule.remove();
  }
});
scopedRules.walkRules(rule => {
  rule.selector = rule.selector.replace(/:root\b/g, ':scope');
});
const own = await readFile(new URL('./src/controls.css', directory), 'utf8');
await writeFile(new URL('controls.css', output), globalRules.toString() + '\n' + scopedRules.toString() + '\n' + own);
console.log('Built scoped real Astryx controls: dist/assets/controls.js and .css');
