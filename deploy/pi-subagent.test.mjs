import assert from 'node:assert/strict';
import { mkdtemp, mkdir, readFile, rm, writeFile, copyFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

if (process.argv.includes('--mode')) {
  const argv = process.argv.slice(2);
  const systemIndex = argv.indexOf('--append-system-prompt');
  const capture = {
    system: systemIndex < 0 ? '' : await readFile(argv[systemIndex + 1], 'utf8'),
    model: argv[argv.indexOf('--model') + 1],
    flags: ['--offline', '--no-approve', '--no-skills', '--no-session'].every(flag => argv.includes(flag)),
    marker: process.env.WORKFLOW_TOOL_SUBAGENT,
  };
  process.stdout.write(JSON.stringify({ type: 'message_end', message: {
    role: 'assistant', content: [{ type: 'text', text: JSON.stringify(capture) }],
    model: capture.model, stopReason: 'stop',
    usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0, cost: { total: 0 } },
  } }) + '\n');
} else {
  const [pkg] = process.argv.slice(2);
  assert.ok(pkg, '提供 pi 1.6.0 npm 包的绝对路径');
  const metadata = JSON.parse(await readFile(join(pkg, 'package.json'), 'utf8'));
  assert.equal(metadata.version, '1.6.0');
  const agentDir = await mkdtemp(join(tmpdir(), 'workflow-tool-pi-'));
  try {
    const extensions = join(agentDir, 'extensions', 'subagent');
    await mkdir(extensions, { recursive: true });
    await mkdir(join(agentDir, 'agents'));
    for (const file of ['index.ts', 'agents.ts']) {
      await copyFile(new URL(`./pi-agent/extensions/subagent/${file}`, import.meta.url), join(extensions, file));
    }
    await writeFile(join(agentDir, 'agents', 'inherit.md'), '---\nname: inherit\ndescription: Test inheritance\n---\n');
    await writeFile(join(agentDir, 'agents', 'own.md'), '---\nname: own\ndescription: Test override\nmodel: workflow-tool/own\n---\n测试角色\n');
    process.env.PI_CODING_AGENT_DIR = agentDir;
    process.env.WORKFLOW_TOOL_AI_RULES = '守则夹具';
    const { discoverAndLoadExtensions } = await import(pathToFileURL(join(pkg, 'dist/core/extensions/loader.js')).href);
    const load = async () => {
      const result = await discoverAndLoadExtensions([], agentDir, agentDir);
      assert.deepEqual(result.errors, []);
      return result.extensions.flatMap(extension => Array.from(extension.tools.values()));
    };
    delete process.env.WORKFLOW_TOOL_SUBAGENT;
    const tool = (await load()).find(tool => tool.definition.name === 'subagent')?.definition;
    assert.ok(tool, '父进程须发现 subagent 工具');
    const ctx = { cwd: agentDir, hasUI: false, model: { provider: 'workflow-tool', id: 'parent' } };
    const run = async (agent, expected) => {
      const result = await tool.execute('test', { agent, task: '接受测试' }, undefined, undefined, ctx);
      assert.equal(result.details.isError, false, JSON.stringify(result));
      assert.deepEqual(JSON.parse(result.content[0].text), {
        model: expected, flags: true, marker: '1',
        system: agent === 'own' ? '守则夹具\n\n测试角色' : '守则夹具',
      });
    };
    process.env.SUBAGENT_MODEL = '';
    await run('inherit', 'workflow-tool/parent');
    process.env.SUBAGENT_MODEL = 'workflow-tool/default';
    await run('inherit', 'workflow-tool/default');
    await run('own', 'workflow-tool/own');
    const project = await tool.execute('test', { agent: 'own', task: '接受测试', agentScope: 'both' }, undefined, undefined, ctx);
    assert.equal(project.details.isError, true);
    process.env.WORKFLOW_TOOL_SUBAGENT = '1';
    assert.equal((await load()).some(tool => tool.definition.name === 'subagent'), false);
  } finally {
    await rm(agentDir, { recursive: true, force: true });
  }
}
