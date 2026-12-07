import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { cp, mkdtemp, mkdir, readFile, writeFile, rm } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { promisify } from 'node:util';

const [appArg, piArg] = process.argv.slice(2);
assert.ok(appArg && piArg, '用法：node deploy/pi-subagent.smoke.mjs <Workflow Tool 可执行文件> <实际 pi 可执行文件>');
const app = resolve(appArg);
const pi = resolve(piArg);
const run = promisify(execFile);
const smokeDir = await mkdtemp(join(tmpdir(), 'workflow-tool-subagent-smoke-'));
const agentDir = join(smokeDir, 'pi-agent');
const userDir = join(smokeDir, 'user');
const MAIN = 'smoke-main';
const SUB = 'smoke-sub';
let requests = [];
let gatewayError;
const gateway = createServer(async (req, res) => {
  try {
    assert.equal(req.url, '/v1/chat/completions');
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const body = JSON.parse(Buffer.concat(chunks).toString('utf8'));
    requests = [...requests, body];
    const isFirst = requests.length === 1;
    const toolCall = {
      index: 0, id: 'call_smoke', type: 'function',
      function: { name: 'subagent', arguments: JSON.stringify({ agent: 'summary', task: '总结输入' }) },
    };
    const delta = isFirst ? { tool_calls: [toolCall] } : { content: requests.length === 2 ? 'child-ok' : 'parent-ok' };
    const frame = (data, finishReason) => `data: ${JSON.stringify({
      id: 'chatcmpl-smoke', object: 'chat.completion.chunk', created: 1, model: body.model,
      choices: [{ index: 0, delta: data, finish_reason: finishReason }],
    })}\n\n`;
    res.writeHead(200, { 'content-type': 'text/event-stream' });
    res.end(frame({ role: 'assistant', ...delta }, null) + frame({}, isFirst ? 'tool_calls' : 'stop') + 'data: [DONE]\n\n');
  } catch (error) {
    gatewayError = error;
    res.writeHead(500).end('invalid smoke request');
  }
});

try {
  await new Promise((ok, fail) => gateway.once('error', fail).listen(0, '127.0.0.1', ok));
  const baseURL = `http://127.0.0.1:${gateway.address().port}/v1`;
  await mkdir(join(smokeDir, 'ai'));
  await mkdir(join(agentDir, 'agents'), { recursive: true });
  await mkdir(userDir);
  const deployed = join(dirname(app), 'pi-agent', 'extensions', 'subagent');
  const extensionDir = join(agentDir, 'extensions', 'subagent');
  await mkdir(extensionDir, { recursive: true });
  for (const name of ['index.ts', 'agents.ts', 'LICENSE']) {
    const file = join(deployed, name);
    const source = new URL(`./pi-agent/extensions/subagent/${name}`, import.meta.url);
    assert.deepEqual(await readFile(file), await readFile(source), file);
    await cp(file, join(extensionDir, name));
  }
  await writeFile(join(smokeDir, 'config.yaml'), `AI_PI_BIN: ${JSON.stringify(pi)}\n`);
  await writeFile(join(smokeDir, 'ai', 'smoke-subagent.yaml'), 'id: smoke-subagent\ntitle: 回环测试\nprompt: 请用 subagent 调用 summary\ntimeout: 20s\n');
  const hasSubagent = ({ tools }) => tools?.some(tool => tool.function.name === 'subagent') ?? false;
  for (const [setting, explicit, expected] of [['', '', MAIN], [SUB, '', SUB], [SUB, MAIN, MAIN], ['', '', MAIN]]) {
    requests = [];
    gatewayError = undefined;
    await writeFile(join(userDir, 'auth.json'), JSON.stringify({
      AI_BASE_URL: baseURL, AI_AUTH_KEY: 'loopback-test-only', AI_MODEL: MAIN, SUBAGENT_MODEL: setting,
    }), { mode: 0o600 });
    await writeFile(join(agentDir, 'agents', 'summary.md'), `---\nname: summary\ndescription: 回环测试\n${explicit ? `model: workflow-tool/${explicit}\n` : ''}---\n`);
    const { stdout, stderr } = await run(app, ['run', 'smoke-subagent', '--kind', 'ai', '--base-dir', smokeDir, '--allow-ai', '--json'], {
      env: { ...process.env, WORKFLOW_TOOL_USER_HOME: userDir }, timeout: 30_000,
    });
    if (gatewayError) throw gatewayError;
    assert.doesNotMatch(stdout + stderr, /failed to load extension|error loading extension/i);
    assert.deepEqual(requests.map(req => req.model), [MAIN, expected, MAIN]);
    assert.deepEqual(requests.map(hasSubagent), [true, false, true]);
    const lines = stdout.trim().split('\n').map(line => JSON.parse(line));
    assert.equal(lines.at(-1)?.success, true, stdout);
    assert.ok(lines.some(line => line.stream === 'ai-tool' && line.line.includes('child-ok')), stdout);
  }
} finally {
  gateway.close();
  await rm(smokeDir, { recursive: true, force: true });
}
