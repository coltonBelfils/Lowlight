// Debugging Lowlight programs and tests through `lowlight dap`, which runs lldb-dap.
const path = require('path');
const vscode = require('vscode');

function escapeRegex(s) {
  return String(s).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function folderFor(filePath) {
  return filePath ? vscode.workspace.getWorkspaceFolder(vscode.Uri.file(filePath)) : undefined;
}

/**
 * The launch configuration that debugs a program, or with `testNames` (bind names, empty for every
 * test in the file) the tests of a file.
 */
function launchConfig(filePath, testNames) {
  const folder = folderFor(filePath);
  const config = {
    type: 'lowlight',
    request: 'launch',
    name: `Debug ${path.basename(filePath)}`,
    program: filePath,
    cwd: folder ? folder.uri.fsPath : path.dirname(filePath),
  };
  if (testNames) {
    config.test = true;
    config.name = `Debug tests in ${path.basename(filePath)}`;
    if (testNames.length > 0) {
      config.run = `^(${testNames.map(escapeRegex).join('|')})$`;
      config.name = testNames.length === 1 ? `Debug test ${testNames[0]}` : config.name;
    }
  }
  return config;
}

async function saveIfDirty(filePath) {
  const doc = vscode.workspace.textDocuments.find((d) => d.uri.fsPath === filePath);
  if (doc && doc.isDirty) {
    await doc.save();
  }
}

/** Starts debugging; resolves with the session once it has started, or undefined. */
async function startDebugging(filePath, testNames) {
  await saveIfDirty(filePath);
  const config = launchConfig(filePath, testNames);
  const started = new Promise((resolve) => {
    const sub = vscode.debug.onDidStartDebugSession((s) => {
      if (s.configuration.name === config.name && s.type === 'lowlight') {
        sub.dispose();
        resolve(s);
      }
    });
    setTimeout(() => {
      sub.dispose();
      resolve(undefined);
    }, 120000);
  });
  if (!(await vscode.debug.startDebugging(folderFor(filePath), config))) {
    return undefined;
  }
  return started;
}

/** Resolves when session ends. */
function sessionEnded(session) {
  return new Promise((resolve) => {
    const sub = vscode.debug.onDidTerminateDebugSession((s) => {
      if (s.id === session.id) {
        sub.dispose();
        resolve();
      }
    });
  });
}

function fileArg(arg) {
  let filePath = typeof arg === 'string' ? arg : '';
  if (filePath.startsWith('file://')) {
    filePath = vscode.Uri.parse(filePath).fsPath;
  }
  if (!filePath) {
    const editor = vscode.window.activeTextEditor;
    if (editor && editor.document.languageId === 'lowlight') {
      filePath = editor.document.uri.fsPath;
    }
  }
  return filePath;
}

/**
 * @param {vscode.ExtensionContext} context
 * @param {{ resolveServerBinary: (ctx: any) => string, resolveStdlibRoot: (ctx: any) => string }} deps
 */
function registerDebugging(context, deps) {
  context.subscriptions.push(
    vscode.debug.registerDebugAdapterDescriptorFactory('lowlight', {
      createDebugAdapterDescriptor() {
        const env = {};
        const stdRoot = deps.resolveStdlibRoot(context);
        if (stdRoot) {
          env.LOWLIGHT_ROOT = stdRoot;
        }
        return new vscode.DebugAdapterExecutable(deps.resolveServerBinary(context), ['dap'], { env });
      },
    }),
    vscode.debug.registerDebugConfigurationProvider('lowlight', {
      // F5 without a launch.json debugs the open file.
      resolveDebugConfiguration(folder, config) {
        if (!config.type && !config.request && !config.name) {
          const filePath = fileArg();
          if (!filePath) {
            vscode.window.showInformationMessage('Open a Lowlight (.ll) file to debug it.');
            return undefined;
          }
          return launchConfig(filePath);
        }
        if (config.request === 'launch' && !config.cwd && folder) {
          config.cwd = folder.uri.fsPath;
        }
        return config;
      },
    }),
    vscode.commands.registerCommand('lowlight.debugFile', async (arg) => {
      const filePath = fileArg(arg);
      if (!filePath) {
        vscode.window.showInformationMessage('Open a Lowlight (.ll) file to debug it.');
        return;
      }
      await startDebugging(filePath);
    }),
    vscode.commands.registerCommand('lowlight.debugTest', async (arg, testName) => {
      const filePath = fileArg(arg);
      if (filePath) {
        await startDebugging(filePath, testName ? [testName] : []);
      }
    })
  );
}

module.exports = { registerDebugging, launchConfig, startDebugging, sessionEnded };
