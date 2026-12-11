// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// The language server and the debugger. The setting jennifer.path names the
// interpreter (default `jennifer` on PATH) for both.
// - `jennifer lsp` starts for `.j` files. Highlighting works without it: when
//   the language client is not installed (`npm install` not run) or
//   `jennifer.server.enabled` is false, the extension only highlights.
// - `jennifer debug --dap` is the debug adapter; it needs no dependency.

"use strict";

const vscode = require("vscode");

let client;

function interpreter() {
  return vscode.workspace.getConfiguration("jennifer").get("path") || "jennifer";
}

function activateDebugger(context) {
  context.subscriptions.push(
    vscode.debug.registerDebugAdapterDescriptorFactory("jennifer", {
      createDebugAdapterDescriptor() {
        return new vscode.DebugAdapterExecutable(interpreter(), ["debug", "--dap"]);
      },
    }),
    vscode.debug.registerDebugConfigurationProvider("jennifer", {
      // F5 with no launch.json: debug the file in the active editor.
      resolveDebugConfiguration(folder, config) {
        if (!config.type && !config.request && !config.name) {
          const editor = vscode.window.activeTextEditor;
          if (!editor || editor.document.languageId !== "jennifer") {
            return config;
          }
          config.type = "jennifer";
          config.request = "launch";
          config.name = "Debug the current file";
          config.program = "${file}";
        }
        if (!config.program) {
          return vscode.window.showErrorMessage("Set \"program\" to the .j file to debug.").then(() => undefined);
        }
        return config;
      },
    })
  );
}

function activateServer(context) {
  const config = vscode.workspace.getConfiguration("jennifer");
  if (!config.get("server.enabled", true)) {
    return;
  }
  let lc;
  try {
    lc = require("vscode-languageclient/node");
  } catch (e) {
    vscode.window.showWarningMessage(
      "Jennifer: the language server is off because vscode-languageclient is not installed; run `npm install` in the extension folder."
    );
    return;
  }
  const command = interpreter();
  const args = ["lsp"].concat(config.get("server.args", []));
  const serverOptions = {
    run: { command, args, transport: lc.TransportKind.stdio },
    debug: { command, args, transport: lc.TransportKind.stdio },
  };
  const clientOptions = {
    documentSelector: [{ scheme: "file", language: "jennifer" }],
    initializationOptions: {
      sysmoddir: config.get("server.sysmoddir", ""),
      include: config.get("server.include", []),
      vendor: config.get("server.vendor", ""),
    },
  };
  client = new lc.LanguageClient("jennifer", "Jennifer language server", serverOptions, clientOptions);
  client.start();
  context.subscriptions.push({ dispose: () => client && client.stop() });
}

function activate(context) {
  activateDebugger(context);
  activateServer(context);
}

function deactivate() {
  return client ? client.stop() : undefined;
}

module.exports = { activate, deactivate };
