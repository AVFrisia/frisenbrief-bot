# NixOS module: runs the frisenbrief-bot daemon as a systemd service.
#
# The non-secret configuration becomes flags on ExecStart; secrets and
# server details come from an environment file (IMAP_HOST /
# IMAP_EMAIL / IMAP_PASSWORD), the same format the README documents —
# flags win over the file, exactly like when running the daemon by
# hand.
{ config
, lib
, pkgs
, utils
, ...
}:

let
  cfg = config.services.frisenbrief-bot;

  # The daemon shells out to the converters (see AGENTS.md); they have
  # to be on the service's PATH or .docx/.pdf/.doc attachments would
  # only be archived, never converted.
  converters = [
    pkgs.pandoc
    pkgs.antiword
    pkgs."poppler-utils" # pdftotext
  ];

  # Flags for the daemon command line. Only non-secret, explicitly set
  # options become flags: the environment file fills in the rest.
  execFlags = utils.escapeSystemdExecArgs (
    lib.optionals (cfg.host != null) [ "--host=${cfg.host}" ]
    ++ lib.optionals (cfg.email != null) [ "--email=${cfg.email}" ]
    ++ lib.optionals (cfg.name != null) [ "--name=${cfg.name}" ]
    ++ lib.optionals (cfg.sentTo != null) [ "--sent-to=${cfg.sentTo}" ]
    ++ lib.optionals (cfg.recipient != null) [ "--recipient=${cfg.recipient}" ]
    ++ [ "--body-min-words=${toString cfg.bodyMinWords}" ]
    ++ lib.optionals (cfg.llmEndpoint != null) [ "--llm-endpoint=${cfg.llmEndpoint}" ]
    ++ lib.optionals (cfg.llmModel != null) [ "--llm-model=${cfg.llmModel}" ]
    ++ lib.optionals (cfg.llmPrompt != null) [ "--llm-prompt=${cfg.llmPrompt}" ]
    ++ lib.optionals (cfg.llmReasoningEffort != null) [ "--llm-reasoning-effort=${cfg.llmReasoningEffort}" ]
    ++ lib.optionals (cfg.llmMaxTokens != null) [ "--llm-max-tokens=${toString cfg.llmMaxTokens}" ]
    ++ [ "--folders=${lib.concatStringsSep "," cfg.folders}" ]
    ++ [ "--interval=${cfg.interval}" ]
    ++ [ "--smtp-port=${toString cfg.smtpPort}" ]
    ++ [ "--state=${cfg.statePath}" ]
    ++ lib.optionals cfg.debug [ "--debug" ]
    ++ cfg.extraOptions
  );
in
{
  options.services.frisenbrief-bot = {
    enable = lib.mkEnableOption "the frisenbrief-bot daemon: it watches IMAP folders, converts the attachments of new mail to LaTeX and replies to each mail with the results";

    package = lib.mkOption {
      type = lib.types.package;
      # No default here: the flake's nixosModules.default wrapper supplies
      # the package built from this repository's pinned nixpkgs (and a
      # user override beats it). A bare import without the wrapper must
      # set the option explicitly.
      description = "The frisenbrief-bot package to run.";
    };

    environmentFile = lib.mkOption {
      type = lib.types.path;
      example = "/run/secrets/frisenbrief-bot.env";
      description = ''
        Environment file loaded by systemd, in the format of the
        repository README. It must set at least IMAP_PASSWORD;
        IMAP_HOST and IMAP_EMAIL are also supported, and LLM_API_KEY
        provides the API key for the optional LLM pass (LLM_ENDPOINT,
        LLM_MODEL, LLM_PROMPT, LLM_REASONING_EFFORT and LLM_MAX_TOKENS
        work there as well). Flags generated from this module's options
        win over the file, like on the command line.
      '';
    };

    host = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "mail.avfrisia.de";
      description = "IMAP (and SMTP) server. Unset: taken from IMAP_HOST in the environment file.";
    };

    email = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "bot@avfrisia.de";
      description = "The bot's mail account. Unset: taken from IMAP_EMAIL in the environment file.";
    };

    name = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "Frisenbrief-Bot";
      description = "Display name for the outgoing mails. Unset: only the address.";
    };

    sentTo = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = "Address an incoming mail must name to be processed. Unset: every mail is processed.";
    };

    recipient = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "redaktion@avfrisia.de";
      description = "Address every converted mail is forwarded to. Unset: each mail is answered on its own recipient address.";
    };

    bodyMinWords = lib.mkOption {
      type = lib.types.int;
      default = 100;
      description = ''
        Mail bodies with at least this many words are converted like
        attachments when the mail has no attachments. 0 disables the
        body pass: attachment-less mails are always skipped.
      '';
    };

    llmEndpoint = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "https://api.openai.com/v1";
      description = ''
        Base URL of an OpenAI-compatible chat-completions endpoint for
        the optional LLM grammar and spelling pass; a URL that already
        ends in /chat/completions is used as-is. The API key comes from
        LLM_API_KEY in the environment file. Unset: the pass is off.
      '';
    };

    llmModel = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "gpt-4o-mini";
      description = "Model identifier for the LLM pass. Must be set together with llmEndpoint.";
    };

    llmPrompt = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = "System prompt for the LLM pass. Unset: the built-in default.";
    };

    llmReasoningEffort = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "none";
      description = ''
        Reasoning effort for the LLM pass, passed to the endpoint as
        reasoning_effort; the supported values depend on the model.
        Unset: the server default applies, which on reasoning models
        can be expensive because reasoning tokens bill as output
        tokens.
      '';
    };

    llmMaxTokens = lib.mkOption {
      type = lib.types.nullOr lib.types.ints.positive;
      default = null;
      example = 4096;
      description = ''
        Token cap for the LLM answer, reasoning tokens included where
        the endpoint counts them. Unset: the server default applies.
      '';
    };

    folders = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ "INBOX" ];
      description = "IMAP folders watched for new mail.";
    };

    interval = lib.mkOption {
      type = lib.types.str;
      default = "5m";
      example = "90s";
      description = "Go duration string: latest time between polls for new mail.";
    };

    smtpPort = lib.mkOption {
      type = lib.types.port;
      default = 587;
      description = "SMTP port of the same server (587 speaks STARTTLS, 465 implicit TLS).";
    };

    statePath = lib.mkOption {
      type = lib.types.str;
      default = "/var/lib/frisenbrief-bot/state.json";
      description = "Where the per-folder progress is kept. Must stay inside the state directory.";
    };

    debug = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = "Log IMAP traffic and debug messages (the password is masked).";
    };

    extraOptions = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Extra flags appended to the daemon command line.";
    };
  };

  config = lib.mkIf cfg.enable {
    assertions = [
      {
        assertion = lib.hasPrefix "/var/lib/frisenbrief-bot/" cfg.statePath;
        message = "services.frisenbrief-bot.statePath must stay inside /var/lib/frisenbrief-bot/ (the StateDirectory the service may write to).";
      }
    ];

    systemd.services.frisenbrief-bot = {
      description = "Frisenbrief-Bot: converts mail attachments to LaTeX and forwards them";
      documentation = [ "https://github.com/AVFrisia/frisenbrief-bot" ];
      wantedBy = [ "multi-user.target" ];
      wants = [ "network-online.target" ];
      after = [ "network-online.target" ];

      # The daemon shells out to the converters; without them on the
      # PATH, .docx/.pdf/.doc attachments would only be archived.
      path = converters;

      serviceConfig = {
        Type = "simple";
        ExecStart = "${lib.getExe cfg.package} daemon ${execFlags}";
        EnvironmentFile = cfg.environmentFile;

        # A failed forward is retried by the daemon itself; the restart
        # is for a dead process, with a moment's grace for the network.
        Restart = "on-failure";
        RestartSec = "10s";
        KillSignal = "SIGTERM";
        TimeoutStopSec = 30;

        # No static user to manage: a dynamic one plus a state
        # directory, writable nowhere else.
        DynamicUser = true;
        StateDirectory = "frisenbrief-bot";

        # Hardening: the daemon needs its state directory, the network
        # and nothing else.
        NoNewPrivileges = true;
        ProtectSystem = "strict";
        ProtectHome = true;
        PrivateTmp = true;
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectControlGroups = true;
        ProtectClock = true;
        RestrictSUIDSGID = true;
        RestrictNamespaces = true;
        RestrictAddressFamilies = [
          "AF_INET"
          "AF_INET6"
          "AF_UNIX"
        ];
        CapabilityBoundingSet = "";
        LockPersonality = true;
        MemoryDenyWriteExecute = true;
        SystemCallArchitectures = "native";
      };
    };
  };
}
