// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//! Zed extension for Jennifer: starts `jennifer lsp` (the language server)
//! and runs `jennifer debug --dap` (the Debug Adapter Protocol server), both
//! over stdio from the `jennifer` binary on the PATH. Zed registers language
//! servers and debug adapters only through an extension.

use zed_extension_api::{
    self as zed, serde_json, DebugAdapterBinary, DebugConfig, DebugRequest, DebugScenario,
    DebugTaskDefinition, LanguageServerId, StartDebuggingRequestArguments,
    StartDebuggingRequestArgumentsRequest, Worktree,
};

const ADAPTER: &str = "Jennifer";

struct JenniferExtension;

impl zed::Extension for JenniferExtension {
    fn new() -> Self {
        JenniferExtension
    }

    fn language_server_command(
        &mut self,
        _id: &LanguageServerId,
        worktree: &Worktree,
    ) -> Result<zed::Command, String> {
        let path = worktree
            .which("jennifer")
            .ok_or_else(|| "jennifer is not on the PATH".to_string())?;
        Ok(zed::Command {
            command: path,
            args: vec!["lsp".to_string()],
            env: Default::default(),
        })
    }

    fn get_dap_binary(
        &mut self,
        adapter_name: String,
        config: DebugTaskDefinition,
        user_provided_debug_adapter_path: Option<String>,
        worktree: &Worktree,
    ) -> Result<DebugAdapterBinary, String> {
        if adapter_name != ADAPTER {
            return Err(format!("unknown debug adapter {adapter_name}"));
        }
        // The `dap.Jennifer.binary` setting, else `jennifer` on PATH.
        let command = user_provided_debug_adapter_path
            .or_else(|| worktree.which("jennifer"))
            .ok_or("jennifer is not on PATH (or set dap.Jennifer.binary in settings.json)")?;
        let value: serde_json::Value =
            serde_json::from_str(&config.config).map_err(|e| e.to_string())?;
        let request = self.dap_request_kind(adapter_name, value)?;
        Ok(DebugAdapterBinary {
            command: Some(command),
            arguments: vec!["debug".into(), "--dap".into()],
            envs: vec![],
            cwd: Some(worktree.root_path()),
            connection: None,
            request_args: StartDebuggingRequestArguments {
                configuration: config.config,
                request,
            },
        })
    }

    fn dap_request_kind(
        &mut self,
        _adapter_name: String,
        config: serde_json::Value,
    ) -> Result<StartDebuggingRequestArgumentsRequest, String> {
        match config.get("request").and_then(|r| r.as_str()) {
            Some("launch") => Ok(StartDebuggingRequestArgumentsRequest::Launch),
            Some("attach") => {
                Err("jennifer debug --dap launches the program; attach is not supported".into())
            }
            _ => Err("set \"request\": \"launch\"".into()),
        }
    }

    fn dap_config_to_scenario(&mut self, config: DebugConfig) -> Result<DebugScenario, String> {
        let launch = match config.request {
            DebugRequest::Launch(l) => l,
            DebugRequest::Attach(_) => {
                return Err(
                    "jennifer debug --dap launches the program; attach is not supported".into(),
                )
            }
        };
        let mut c = serde_json::json!({
            "request": "launch",
            "program": launch.program,
            "args": launch.args,
            "stopOnEntry": config.stop_on_entry.unwrap_or(false),
        });
        if let Some(cwd) = launch.cwd {
            c["cwd"] = cwd.into();
        }
        if !launch.envs.is_empty() {
            c["env"] = launch
                .envs
                .into_iter()
                .map(|(k, v)| (k, serde_json::Value::String(v)))
                .collect::<serde_json::Map<_, _>>()
                .into();
        }
        Ok(DebugScenario {
            label: config.label,
            adapter: config.adapter,
            build: None,
            config: c.to_string(),
            tcp_connection: None,
        })
    }
}

zed::register_extension!(JenniferExtension);
