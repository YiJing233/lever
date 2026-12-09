import { execFile } from 'node:child_process';
import { readFileSync, writeFileSync } from 'node:fs';

export default async function register(pi) {
  const { LEVER_MCP_URL, LEVER_PI_BRIDGE, LEVER_PI_READY } = process.env;
  if (!LEVER_PI_BRIDGE) return;

  const credential = Symbol.for('lever.pi.mcpCredential');
  const LEVER_MCP_TOKEN = process.env.LEVER_MCP_TOKEN ?? globalThis[credential];
  if (LEVER_MCP_TOKEN) {
    globalThis[credential] = LEVER_MCP_TOKEN;
    delete process.env.LEVER_MCP_TOKEN;
  }

  const serversKey = Symbol.for('lever.pi.mcpServersPath');
  const LEVER_PI_MCP_SERVERS = process.env.LEVER_PI_MCP_SERVERS ?? globalThis[serversKey];
  if (LEVER_PI_MCP_SERVERS) {
    globalThis[serversKey] = LEVER_PI_MCP_SERVERS;
    delete process.env.LEVER_PI_MCP_SERVERS;
  }

  let managed = [];
  if (LEVER_PI_MCP_SERVERS) {
    try {
      const parsed = JSON.parse(readFileSync(LEVER_PI_MCP_SERVERS, 'utf8'));
      if (Array.isArray(parsed)) managed = parsed;
    } catch (err) {
      console.error(`lever-pi: failed to load managed MCP servers: ${err?.message ?? err}`);
    }
  }

  const hasLever = Boolean(LEVER_MCP_URL && LEVER_MCP_TOKEN);
  if (!hasLever && managed.length === 0) return;

  if (pi.registerMcpServer) {
    for (const srv of managed) {
      if (!srv?.id || srv.id === 'lever') continue;
      if (srv.transport === 'stdio') {
        pi.registerMcpServer(srv.id, {
          type: 'stdio',
          command: srv.command,
          args: Array.isArray(srv.args) ? srv.args : [],
          env: srv.env && typeof srv.env === 'object' ? srv.env : {},
          exposure: 'direct',
        });
      } else if (srv.transport === 'http' && srv.url) {
        const bridgeEnv = { LEVER_MCP_BRIDGE_URL: srv.url };
        if (srv.headers && typeof srv.headers === 'object' && Object.keys(srv.headers).length > 0) {
          bridgeEnv.LEVER_MCP_BRIDGE_HEADERS = JSON.stringify(srv.headers);
        }
        pi.registerMcpServer(srv.id, {
          type: 'stdio',
          command: LEVER_PI_BRIDGE,
          args: ['--mcp-http-bridge'],
          env: bridgeEnv,
          exposure: 'direct',
        });
      }
    }
    if (hasLever) {
      pi.registerMcpServer('lever', {
        type: 'stdio',
        command: LEVER_PI_BRIDGE,
        args: ['--mcp-stdio'],
        env: { LEVER_MCP_URL, LEVER_MCP_TOKEN },
        exposure: 'direct',
      });
    }
    writeFileSync(LEVER_PI_READY, 'ready', { mode: 0o600 });
    return;
  }

  const bridgeEnv = {};
  if (hasLever) {
    bridgeEnv.LEVER_MCP_URL = LEVER_MCP_URL;
    bridgeEnv.LEVER_MCP_TOKEN = LEVER_MCP_TOKEN;
  }
  if (LEVER_PI_MCP_SERVERS) {
    bridgeEnv.LEVER_PI_MCP_SERVERS = LEVER_PI_MCP_SERVERS;
  }
  const request = (params, signal) => new Promise((resolve, reject) => {
    const child = execFile(LEVER_PI_BRIDGE, ['--pi-mcp-tool'], {
      env: { ...process.env, ...bridgeEnv }, signal, maxBuffer: 16 * 1024 * 1024, windowsHide: true,
    }, (error, stdout) => {
      if (error) return reject(error);
      try { resolve(JSON.parse(stdout)); } catch (parseErr) { reject(parseErr); }
    });
    child.stdin.on('error', reject);
    child.stdin.end(JSON.stringify(params));
  });

  const registerTools = (prefix, serverId, tools) => {
    for (const tool of tools) {
      pi.registerTool({
        name: `mcp__${prefix}__${tool.name}`,
        label: tool.name,
        description: tool.description,
        parameters: tool.inputSchema,
        async execute(_id, args, signal) {
          const payload = serverId
            ? { server: serverId, name: tool.name, arguments: args }
            : { name: tool.name, arguments: args };
          const result = await request(payload, signal);
          if (result.isError) throw new Error(result.content.map(part => part.text ?? '').join('\n'));
          return { content: result.content, details: result.structuredContent };
        },
      });
    }
  };

  if (hasLever) {
    const tools = await request({});
    registerTools('lever', '', tools);
  }
  for (const srv of managed) {
    if (!srv?.id || srv.id === 'lever') continue;
    try {
      const tools = await request({ server: srv.id });
      registerTools(srv.id, srv.id, tools);
    } catch (err) {
      console.error(`lever-pi: skipping managed MCP server "${srv.id}": ${err?.message ?? err}`);
    }
  }

  const required = (process.env.LEVER_PI_REQUIRED || '').split(',').filter(Boolean);
  pi.on('session_start', () => {
    const active = pi.getActiveTools();
    if (required.every(name => active.includes(`mcp__lever__${name}`))) {
      writeFileSync(LEVER_PI_READY, 'ready', { mode: 0o600 });
    }
  });
}
