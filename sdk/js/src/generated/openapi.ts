// Generated from api/admin/openapi.yaml by scripts/generate.ts. Do not edit.
export interface paths {
    "/admin/v1/accounts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** accounts */
        get: operations["accounts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/counters": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** counters */
        get: operations["counters"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/status": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * gateway overview
         * @description The state of the gateway at this instant: version, process start, call counts by stage, account counts, models without a callable account, running projects and the latest reload request. It is not the Codex login session status, which is POST /admin/v1/codex/login/status. Takes no query parameters. The call figures and the account figures come from the same instant as snapshot_at.
         */
        get: operations["status"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/config": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * effective configuration
         * @description The effective configuration with secrets removed: no key value, no proxy address and no admin settings. Takes no query parameters. The values follow the latest reload of the configuration file.
         */
        get: operations["config"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/plugins": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * slots and plugins
         * @description Every plugin that declares a slot, grouped by slot, with whether it is built in and whether it is enabled now. Takes no query parameters. It carries no run state; failures are in counters.
         */
        get: operations["plugins"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/pricing": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * price table in force
         * @description The price table that new calls are priced with, where its prices and exchange rates come from, and the prices of every model the accounts serve now. A call keeps the table that was in force when it began, so its own price_version may differ. This is the only route that gives prices; amounts of calls are in GET /admin/v1/calls and its relatives. Prices come from the configuration file and from the settings made in the console, which go first for the same target. pricing_unavailable when pricing is not enabled. Takes no query parameters.
         */
        get: operations["pricing"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/pricing/overrides/set": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * set the price or price rate of one target in a browser session
         * @description Creates the setting of one target or replaces it as a whole. A target is one model for all accounts (upstream_model alone), one model of one account (both), every model of one account (account and upstream_model "*"), or the official price rate of one account (account alone). The first three need price, the last needs price_rate; any other combination gives bad_request. The setting goes before the configuration file for the same target. Calls that arrive after this answer use the new price; calls that began earlier keep theirs. account_not_found when no such account exists now, a template account included; whether the model is served is not checked. price_not_convertible when the currency has no exchange rate to the ledger currency or the converted price is out of range. revision_conflict when expected_revision is not the revision in force. too_many_overrides when a new target would be setting 1001. pricing_unavailable when pricing is not enabled or the pricing plugin takes no settings.
         */
        post: operations["set_price_override"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/pricing/overrides/delete": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * clear the price setting of one target in a browser session
         * @description Clears one setting; the target goes back to the configuration file, then to the official catalog, and without either has no price. The target is written as for pricing/overrides/set. Whether the account exists is not checked, so settings left by a deleted account can be cleared. not_found when the target has no setting. revision_conflict when expected_revision is not the revision in force. pricing_unavailable when pricing is not enabled or the pricing plugin takes no settings.
         */
        post: operations["delete_price_override"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/capabilities": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * session status, enabled features and effective permissions
         * @description Session authentication status, read-only feature flags derived from the same projections as plugins and config, and the caller's effective permission set in ascending order. Takes no query parameters. Serves as the console's session and capability probe.
         */
        get: operations["capabilities"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/accounts/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * show one account
         * @description The account fields of accounts plus the account file content without credential and proxy. Takes no query parameters. An id that is not a valid account id or is not in the account table gives 404 account_not_found, a template account gives 400 template_account.
         */
        get: operations["account"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/accounts/clear-cooldown": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** clear cooldown */
        post: operations["clear_cooldown"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/accounts/reset-breaker": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * let the next call try an account whose breaker is open
         * @description Ends the cooldown of an open breaker at once and starts its reopen count again. The breaker stays open, the next call given to the account tries it, and only the success of that call closes the breaker; no request is sent for the check. A breaker that is half open or closed stays as it is and gives reset false. Cooldowns stay; clear-cooldown ends those.
         */
        post: operations["reset_breaker"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/accounts/restore": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** restore */
        post: operations["restore"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/accounts/refresh-models": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * refresh the model list of an account
         * @description Discovers the models of one account now and waits for the result, at most about 15 seconds; a pull already running for the account is joined. The answer never carries upstream error text.
         */
        post: operations["refresh_models"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/reload": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * reload
         * @description Request body is optional and ignored, including non-JSON bytes; the 65536-byte limit still applies. Waiting is bounded to 60 seconds.
         */
        post: operations["reload"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/accounts/create": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * create account
         * @description The written account file gets auto_models true when the definition has neither a non-empty models nor auto_models, the account is not a template and its adapter can list models; accounts/update never adds it.
         */
        post: operations["create_account"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/accounts/update": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** update account */
        post: operations["update_account"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/accounts/delete": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** delete account */
        post: operations["delete_account"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/presets": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * public upstream presets
         * @description Public upstream presets only; takes no query parameters and is not a session probe (use GET /admin/v1/capabilities). Includes minimax-token (api.minimax.cn/v1; legacy host api.minimaxi.com is also accepted) and minimax-token-intl (api.minimax.io/v1), both openai-compat with plan minimax-token. Also includes kimi-code (api.kimi.com/coding/v1) and kimi-code-intl (api.kimi.ai/coding/v1), both openai-compat with plan kimi-code.
         */
        get: operations["presets"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/codex/login/start": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Codex device login start */
        post: operations["codex_login_start"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/codex/login/relogin": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Codex device login for an existing account */
        post: operations["codex_login_relogin"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/codex/login/status": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Codex device login status */
        post: operations["codex_login_status"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/codex/login/cancel": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Codex device login cancel */
        post: operations["codex_login_cancel"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/bootstrap": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** initialize the first administrator using the one-time bootstrap token file */
        post: operations["bootstrap"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/sign-in": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** browser sign-in */
        post: operations["sign_in"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/sign-out": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** browser sign-out */
        post: operations["sign_out"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/password": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** change the signed-in user's own password */
        post: operations["change_my_password"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/tokens": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list the current user's personal management API tokens
         * @description Metadata for all gwa_ personal management API tokens owned by the authenticated actor. Never returns plaintext or hashes. Takes no query parameters.
         */
        get: operations["my_tokens"];
        put?: never;
        /** issue a personal gwa_ management API token in a browser session */
        post: operations["create_my_token"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/tokens/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** revoke one of the current user's personal management API tokens */
        post: operations["revoke_my_token"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/calls": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list calls
         * @description Finished calls whose end falls in the window, or with segment=running the calls in flight. All filters are combined with and. Rows never carry error texts, upstream request ids or X-Godwit- headers. Sorting and paging are done before the page is cut; total is the number of matches. With event or event_impact the answer depends on the ledger also for segment=running; a ledger that is not enabled, not ready or failing answers 503, and with events.running false segment=running answers an empty list. With event or event_impact, ledger_failed also covers an exceeded derivation budget and an answer larger than the output_bytes limit. pricing_status, cost_missing and list_unpriced never match a call in flight, whatever their value. While pricing is not enabled, a request that uses any of them, or sort_by=cost or list_cost, answers 503 pricing_unavailable, after its parameters are validated and before the ledger is asked; other requests are answered with null amounts.
         */
        get: operations["calls"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/calls/stats": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * count calls by group and by time
         * @description Counts of the finished calls whose end falls in the window, with the filters of GET /admin/v1/calls (all combined with and) except segment=running, phase, measure, sorting and paging, which are rejected. The total and every group carry the same metrics, except that adapter and category groups carry no waits; time buckets follow the end instant of a call and are listed only when they hold calls. The answer never carries error texts, upstream request ids or X-Godwit- headers. With event or event_impact, ledger_failed also covers an exceeded derivation budget and an answer larger than the output_bytes limit. While pricing is not enabled, a request that uses pricing_status, cost_missing or list_unpriced answers 503 pricing_unavailable, after its parameters are validated and before the ledger is asked; other requests are answered with null amounts and null cost counts.
         */
        get: operations["calls_stats"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/calls/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * show one call
         * @description One call, in flight or finished. {id} is the call id, or id@process_start to address one process. The request accepts an RFC 3339 UTC instant with zero to nine fractional digits and a literal Z, the answer always gives process_start with nine. A call in flight is looked up first; a bare id otherwise takes the record of the latest process. Takes no query parameters. This is the only route that gives the recorded error texts. When events is computed, ledger_failed also covers an exceeded derivation budget and an answer larger than the output_bytes limit.
         */
        get: operations["call_detail"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/live/stream": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * watch all calls in flight and queued in a browser session
         * @description The calls of every project, by project, model and account, without request or answer content, tokens, costs or error texts. Every frame is the complete state of one beat and never a change to an earlier frame, so a lost frame needs no repair; there is no id field and Last-Event-ID is not read. Beats fall on each half second of the gateway clock. A beat that differs from the previous frame only in snapshot_at is not sent, and a comment line is written after 10 seconds without a frame. The user and the session are checked again before every write, and a stream that may not go on ends with event bye. One user may hold 4 streams over all sessions and all administrators 32; more give live_streams_full with Retry-After: 30. live_unavailable with Retry-After: 5 while the gateway stops. Needs no ledger. Takes no query parameters.
         */
        get: operations["live_stream"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/events": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list account pool events
         * @description Account pool events (quota exhausted, rate limited, upstream down, credential locked, slow first token) whose active interval meets the window; an event in progress counts as ending at the answer instant. All filters are combined with and. Sorting and paging are done before the page is cut; total is the number of matches. partial false does not prove the answer complete. events_config is the configuration this derivation used and has the same value as events of GET /admin/v1/config. recovers_at is set only when recovery is open and is the latest expiry among the open cooldown spans of the accounts involved that lie after the answer instant, which differs in derivation and precision from recovers_at of an account. affected_calls counts the calls the event touched. The answer has no bucket_ms. With period=all the window from is the start of the earliest event (the answer instant when there is none) and clipped is true when the ledger index has been trimmed, unlike the always false clipped of calls with period=all. When the window is clipped only the events still active after from are listed. ledger_failed also covers an exceeded derivation budget and an answer larger than the output_bytes limit.
         */
        get: operations["events"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/events/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * show the impact of one event
         * @description One account pool event with its impact grouped by project, impact class, error code and policy, and the totals per class. {id} is the event id. Takes no query parameters. The window runs from the started_at of the event to the answer instant, requested_from and period are null, and clipped true means the ledger index has already trimmed records after the event start; from is then still the started_at of the event and is not pushed later. The filter of an impact group holds query parameters of GET /admin/v1/calls. partial false does not prove the answer complete. events_config is the configuration this derivation used and has the same value as events of GET /admin/v1/config. recovers_at is set only when recovery is open and is the latest expiry among the open cooldown spans of the accounts involved that lie after the answer instant, which differs in derivation and precision from recovers_at of an account. affected_calls counts the calls the event touched. The answer has no bucket_ms. ledger_failed also covers an exceeded derivation budget and an answer larger than the output_bytes limit.
         */
        get: operations["event_detail"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/sources": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list the current user's sources
         * @description Only the shared accounts the current user may use, in ascending order of ID. summary counts these accounts and no others. Takes no query parameters.
         */
        get: operations["my_sources"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/projects": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list the current user's projects
         * @description The shared projects the current user is a member of and the personal project ~<username>, in ascending order of name. own_summary counts only calls made with keys of the current user. Takes no query parameters.
         */
        get: operations["my_projects"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/projects/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * show one of the current user's projects
         * @description The same object as in the list. A project of others and a name that does not exist give the same not_found. A slash in the name is sent as %2F. Takes no query parameters.
         */
        get: operations["my_project"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/calls": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list the current user's calls
         * @description Calls made with keys of the current user, archived keys included. Finished calls whose end falls in the window, or with segment=running the calls in flight. All filters are combined with and. A key_id of others and one that does not exist give the same not_found; so does a project that is neither none, nor a project of the current user, nor named by a call of the current user. An account the current user may no longer use is null. Amounts are at list prices only. cost_missing and list_unpriced never match a call in flight, whatever their value. While pricing is not enabled, a request that uses any of them, or sort_by=list_cost, answers 503 pricing_unavailable, after its parameters are validated and before the ledger is asked; other requests are answered with null amounts.
         */
        get: operations["my_calls"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/calls/stats": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * count the current user's calls by group and by time
         * @description Counts of the finished calls made with keys of the current user, with the filters of GET /admin/v1/my/calls except segment=running, phase, measure, sorting and paging, which are rejected. key_id and project follow the same not_found rule. Amounts are at list prices only. While pricing is not enabled, a request that uses cost_missing or list_unpriced answers 503 pricing_unavailable, after its parameters are validated and before the ledger is asked; other requests are answered with null amounts and null cost counts.
         */
        get: operations["my_calls_stats"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/calls/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * show one of the current user's calls
         * @description One call, in flight or finished. {id} is the call id, or id@process_start to address one process. A call of others and one that does not exist give the same not_found. The answer never carries recorded error texts, upstream request ids, skipped sources or events. Takes no query parameters.
         */
        get: operations["my_call"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/live/stream": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * watch the calls of the current user in flight and queued in a browser session
         * @description Only calls made with keys of the current user, by project, key and model, for administrators as well. No field tells of an account, of calls of others or of totals of the gateway. Every frame is the complete state of one beat and never a change to an earlier frame, so a lost frame needs no repair; there is no id field and Last-Event-ID is not read. Beats fall on each half second of the gateway clock. A beat that differs from the previous frame only in snapshot_at is not sent, and a comment line is written after 10 seconds without a frame. The user and the session are checked again before every write, and a stream that may not go on ends with event bye. One user may hold 4 streams over all sessions and all users of this route 128; more give live_streams_full with Retry-After: 30. live_unavailable with Retry-After: 5 while the gateway stops. Needs no ledger. Takes no query parameters.
         */
        get: operations["my_live_stream"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/keys": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list the current user's keys
         * @description Never the key or its hash. Models, sources and source tags the current user may no longer use are left out, and has_revoked_entries is true.
         */
        get: operations["my_keys"];
        put?: never;
        /**
         * create a personal key in a browser session
         * @description A project, model, account or source tag that does not exist and one the current user may not use give the same invalid_scope. The answer is the only place that ever gives the plaintext key.
         */
        post: operations["create_my_key"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/keys/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * show one of the current user's keys
         * @description The same object as in the list, active or archived. A key of others and one that does not exist give the same not_found. Takes no query parameters.
         */
        get: operations["my_key"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/keys/derive": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * derive a child of a personal key in a browser session
         * @description The child can never do more than the parent. A child key cannot be a parent. The answer is the only place that ever gives the plaintext key.
         */
        post: operations["derive_my_key"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/keys/rotate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * replace the secret of a personal key in a browser session
         * @description The old secret stops working at once. ID, settings and child keys stay as they are. The answer is the only place that ever gives the plaintext key.
         */
        post: operations["rotate_my_key"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/keys/narrow": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * narrow a personal key in a browser session
         * @description At least one setting must be given; an absent setting stays as it is. A setting that would allow more than before is refused with invalid_scope.
         */
        post: operations["narrow_my_key"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/keys/disable": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * disable a personal key permanently
         * @description Also disables its child keys at once. A key of others and one that does not exist give the same not_found.
         */
        post: operations["disable_my_key"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/users": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list users
         * @description Every user in ascending order of username, with groups, shared projects and personal access settings. Never a password or its hash. Takes no query parameters.
         */
        get: operations["team_users"];
        put?: never;
        /**
         * create a user in a browser session
         * @description The new user must change the password at the first sign-in. A personal project ~<username> exists from this moment on. A username is never used twice, a disabled user keeps it.
         */
        post: operations["create_user"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/users/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * show one user
         * @description One user by ID, the same object as in the list. Takes no query parameters.
         */
        get: operations["team_user"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/users/role": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * change the role of a user in a browser session
         * @description A change from member to admin clears extra_sources and extra_models in the same step. The last active administrator cannot become a member.
         */
        post: operations["change_user_role"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/users/reset-password": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * set a temporary password for another user in a browser session
         * @description Ends every browser session of the user, who must change the password at the next sign-in. The own ID is refused with bad_request; the own password is changed with my/password.
         */
        post: operations["reset_user_password"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/users/enable": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * enable a disabled user with a new temporary password in a browser session
         * @description The user must change the password at the first sign-in. The password the user had when disabled is refused with bad_request. Sessions, management tokens and keys revoked when the user was disabled stay revoked.
         */
        post: operations["enable_user"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/users/disable": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * disable a user
         * @description Permanently revokes every management token and every key of the user and ends the browser sessions. The last active administrator cannot be disabled. Disabling a disabled user succeeds and changes nothing.
         */
        post: operations["disable_user"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/users/access": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * change the personal access settings of a user
         * @description At least one of the four settings must be given. An absent setting stays as it is, null removes it. extra_sources and extra_models are only for members; a value other than null for an administrator is refused with bad_request.
         */
        post: operations["change_user_access"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/groups": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list groups
         * @description Every group in ascending order of name. Takes no query parameters.
         */
        get: operations["team_groups"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/groups/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * show one group
         * @description One group by name, the same object as in the list. Takes no query parameters.
         */
        get: operations["team_group"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/groups/create": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * create a group
         * @description Without source_access the group grants no source; without model_access it grants every model. members are user IDs.
         */
        post: operations["create_group"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/groups/update": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * change a group
         * @description At least one field besides name must be given; an absent field stays as it is. members replaces the whole list.
         */
        post: operations["update_group"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/groups/delete": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * delete a group
         * @description Its members lose what only this group granted.
         */
        post: operations["delete_group"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/projects": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list projects
         * @description The projects of the configuration file that set at least one field, the stored shared projects and the personal projects of active users, in ascending order of name. Takes no query parameters.
         */
        get: operations["team_projects"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/projects/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * show one project
         * @description One project by name, the same object as in the list. A slash in the name is sent as %2F. Takes no query parameters.
         */
        get: operations["team_project"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/projects/create": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * create a stored project
         * @description A name used by a stored project or by the configuration file is refused with name_conflict. Names that start with ~ and the name none are refused with bad_request. The project is in force when the answer is given.
         */
        post: operations["create_project"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/projects/update": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * change a stored project
         * @description At least one setting must be given; an absent setting stays as it is, null removes it. A personal project ~<username> can be changed. A project of the configuration file is read-only and refused with config_read_only.
         */
        post: operations["update_project"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/projects/delete": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * delete a stored project
         * @description Also removes its memberships. A project of the configuration file is read-only and refused with config_read_only; a personal project cannot be deleted.
         */
        post: operations["delete_project"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/projects/members/grant": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * make a user a member of a shared project
         * @description The project may come from the configuration file or from the store. Granting an existing membership succeeds and changes nothing. A personal project is refused with bad_request.
         */
        post: operations["grant_project_member"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/projects/members/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * take a user out of a shared project
         * @description A membership that does not exist answers not_found. A personal project is refused with bad_request.
         */
        post: operations["revoke_project_member"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/keys": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list stored keys
         * @description The stored caller keys of every user, newest first. Never the key or its hash. The static keys of the configuration file are listed by config.
         */
        get: operations["team_keys"];
        put?: never;
        /**
         * create a key for a user in a browser session
         * @description The key can never do more than its owner. The answer is the only place that ever gives the plaintext key.
         */
        post: operations["create_key"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/keys/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * show one stored key
         * @description One stored key by ID, active or archived, the same object as in the list. Takes no query parameters.
         */
        get: operations["team_key"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/keys/derive": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * derive a child key in a browser session
         * @description The child belongs to the owner of the parent and can never do more than the parent. A child key cannot be a parent. The answer is the only place that ever gives the plaintext key.
         */
        post: operations["derive_key"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/keys/rotate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * replace the secret of a key in a browser session
         * @description The old secret stops working at once. ID, settings and child keys stay as they are. The answer is the only place that ever gives the plaintext key.
         */
        post: operations["rotate_key"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/keys/access": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * narrow or widen a key in a browser session
         * @description At least one setting must be given; an absent setting stays as it is, null removes it. The key stays inside the scope of its owner and of its parent. A key bound to one project cannot become a key with a project list, nor the other way round. Expired keys do not count against active key limits, and extending an expired key re-checks the per-user and per-parent active limits.
         */
        post: operations["change_key_access"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/keys/disable": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * disable a key permanently
         * @description Also disables its child keys at once. Disabling a disabled key succeeds and changes nothing.
         */
        post: operations["disable_key"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budgets": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list every team budget with its count
         * @description Every configured and stored budget with what it has counted, the settings the counting uses, and the models that budgets in list_cost cover without a list price. All counts belong to one instant. Takes no query parameters. budgets_unavailable when team budgets are not enabled.
         */
        get: operations["budgets"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budgets/create": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * create a budget in a browser session
         * @description Creates a stored budget with managed_by admin. A scope with none of project, user_id and key_id covers every call. not_found for an unknown project, user or key, and for a disabled user. The count starts at the beginning of the current cycle from the kept count log, and backfilling is true until that is done; a total budget starts at created_at.
         */
        post: operations["create_budget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budgets/update": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * change the cap, mode or note of a budget in a browser session
         * @description At least one of cap, enforce and note must be given; an absent field stays as it is, and writing the value in force succeeds. Scope, model_pattern, metric and cycle never change; create another budget instead. The count stays. managed_by stays, so a member may change a budget of their own again afterwards. config_read_only for a budget from the configuration file.
         */
        post: operations["update_budget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budgets/delete": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * delete a budget in a browser session
         * @description Deletes a stored budget. Creating the same budget again counts from the kept count log, so it does not start at zero, except for a total budget, which starts at its new created_at. config_read_only for a budget from the configuration file.
         */
        post: operations["delete_budget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budgets/reset": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * start the count of a budget again in a browser session
         * @description Counts the current cycle of this one budget from now on; counted_since tells the instant, cycle_start and cycle_end stay. A total budget keeps counting from this instant. Calls in progress stay in reserved. Works for a budget from the configuration file as well.
         */
        post: operations["reset_budget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/budgets": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * list the budgets that apply to the current user
         * @description Budgets on the current user and their keys in own, and budgets the current user shares with others in shared. Budgets of other users, of projects the current user may not use, and administrator budgets that cover none of the models the current user may use are left out without a hint. Takes no query parameters. budgets_unavailable when team budgets are not enabled.
         */
        get: operations["my_budgets"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/budgets/create": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * create a budget on a key of the current user in a browser session
         * @description Creates a stored budget with managed_by member on one key of the current user, child keys included. A key that does not exist and one of another user give the same not_found. A key may have 8 and a user 32 of these budgets; more give too_many_budgets. The four write routes of this group together succeed at most 10 times a minute per user; more give rate_limited.
         */
        post: operations["create_my_budget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/budgets/update": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * change a budget of the current user in a browser session
         * @description At least one of cap, enforce and note must be given; an absent field stays as it is, and writing the value in force succeeds. Only for a budget with editable true. A budget that GET /admin/v1/my/budgets does not list gives not_found, whether it exists or not; a listed budget that an administrator or the configuration file manages gives forbidden.
         */
        post: operations["update_my_budget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/budgets/delete": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * delete a budget of the current user in a browser session
         * @description Also works when the key is disabled or expired, so that old budgets stop counting against the limits of the user. not_found and forbidden as for update.
         */
        post: operations["delete_my_budget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/my/budgets/reset": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * start the count of a budget of the current user again in a browser session
         * @description Counts the current cycle of this one budget from now on; counted_since tells the instant, cycle_start and cycle_end stay. not_found and forbidden as for update.
         */
        post: operations["reset_my_budget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
}
export type webhooks = Record<string, never>;
export interface components {
    schemas: {
        BootstrapRequest: {
            bootstrap_token: string;
            username: string;
            password: string;
        };
        BootstrapResult: {
            /** @constant */
            result: "initialized";
            actor: components["schemas"]["CapabilitiesActor"];
        };
        SignInRequest: {
            username: string;
            password: string;
        };
        SignInResult: {
            /** @constant */
            result: "signed_in";
            /** Format: date-time */
            expires_at: string;
            must_change_password: boolean;
        };
        SignOutResult: {
            /** @constant */
            result: "signed_out";
        };
        ChangePasswordRequest: {
            current_password: string;
            new_password: string;
        };
        ChangePasswordResult: {
            /** @constant */
            result: "password_changed";
        };
        AdminTokenItem: {
            id: string;
            prefix: string;
            name: string;
            permissions: components["schemas"]["CapabilitiesPermission"][];
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            expires_at: string | null;
            /** @enum {string} */
            status: "active" | "revoked" | "expired";
        };
        MyTokensAnswer: {
            tokens: components["schemas"]["AdminTokenItem"][];
        };
        CreateMyTokenRequest: {
            name: string;
            permissions?: components["schemas"]["CapabilitiesPermission"][] | null;
            /** Format: date-time */
            expires_at?: string | null;
        };
        CreateMyTokenResult: {
            token: string;
            item: components["schemas"]["AdminTokenItem"];
        };
        RevokeMyTokenRequest: {
            id: string;
        };
        RevokeMyTokenResult: {
            id: string;
            /** @constant */
            result: "revoked";
        };
        AccountRequest: {
            account: string;
        };
        Quota: {
            balances?: components["schemas"]["QuotaBalance"][];
            /** Format: date-time */
            observed_at: string | null;
            windows: {
                name: string;
                used_percent: number;
                /** Format: date-time */
                resets_at: string | null;
                span_seconds: number | null;
            }[];
        };
        QuotaBalance: {
            currency: string;
            total: string;
            granted: string;
            topped_up: string;
        };
        Breaker: {
            /** @enum {unknown} */
            state: "closed" | "open" | "half_open";
            /** Format: date-time */
            open_until: string | null;
            consecutive_failures: number;
            samples: number;
            failures: number;
            health: number | null;
        };
        Accounts: {
            snapshot_at: components["schemas"]["SnapshotAt"];
            /**
             * @description file when the discovery directory was canonicalized at start-up, memory when model lists are discovered again after a restart.
             * @enum {unknown}
             */
            discovery_storage: "file" | "memory";
            accounts: components["schemas"]["Account"][];
        };
        /**
         * Format: date-time
         * @description The instant of this read, taken once per request: quota windows, breaker expiry and the account states are all evaluated at it. RFC 3339 UTC with exactly nine fractional digits. The state is the server's judgement at this instant; the times inside an account object, such as open_until and recovers_at, are stored values at whole-second precision, so a client must not recompute the state from them.
         */
        SnapshotAt: string;
        Account: components["schemas"]["AccountFields"];
        AccountDetail: components["schemas"]["AccountFields"] & {
            snapshot_at: components["schemas"]["SnapshotAt"];
            /** @description The account file object without credential and proxy, present when file_status is current or changed. The settings key is absent, an object or null exactly as written in the file. */
            file: components["schemas"]["AccountFile"] | null;
            /**
             * @description current: the file is the version in force. changed: the file differs from the version in force or is not registered. missing: no such file. unreadable: the read failed. invalid: the file fails validation.
             * @enum {unknown}
             */
            file_status: "current" | "changed" | "missing" | "unreadable" | "invalid";
        };
        AccountFile: {
            adapter: string;
            settings?: {
                [key: string]: unknown;
            } | null;
            /** @description As written in the file; absent when it is not written. */
            source_tags?: string[] | null;
        } & {
            [key: string]: unknown;
        };
        AccountFields: {
            id: string;
            adapter: string;
            /** @description The source_tags field of the account file, in ascending order; empty when it is not written and for a template account. */
            source_tags: string[];
            /** @description The set served now: written caller names, then names from the discovered list. Runtime state without aliases; do not write it back as the models patch of accounts/update. */
            models: string[];
            /** @description Written caller names in account file order. Runtime state; do not write it back as the models patch of accounts/update. */
            configured_models: string[];
            /** @description The auto_models field of the account file. */
            auto_models: boolean;
            /** @description The exclude_models field of the account file; empty when it is not written. */
            exclude_models: string[];
            /** @description null when the adapter cannot list models. */
            discovery: components["schemas"]["Discovery"] | null;
            generation: number;
            /** Format: date-time */
            cooldown_until: string | null;
            credential_locked: boolean;
            model_cooldowns: {
                model: string;
                /** Format: date-time */
                until: string | null;
            }[];
            quota: components["schemas"]["Quota"] | null;
            breaker: components["schemas"]["Breaker"];
            /** @description Account-level admission figures: active is the number of calls holding an admission slot of this account now, queued is the length of its admission queue. A call that waits on several accounts of the same model at once is in the queue of each of them but takes a queue_limit place on one of them only, so queued can be larger than queue_limit and the queued figures of the accounts can add up to more than the calls waiting. They are counted per account and not by call stage, so they cannot be added to or compared with the stage figures of status. */
            admission: {
                active: number;
                queued: number;
            };
            /** @description Effective limits; 0 means the limit is not applied. */
            limits: {
                max_concurrency: number;
                queue_limit: number;
                queue_wait_seconds: number;
                max_rpm: number;
            };
            /** @description Effective weight; an omitted or 0 weight is 1. */
            weight: number;
            priority: number;
            /** @description The preset whose adapter equals the account adapter and whose settings are a subset of the account settings, or null when none or more than one matches. */
            preset: string | null;
            /** @description True exactly when the account's own proxy field is not empty, the literal direct included; a proxy inherited from the global setting is not counted, and the address is never given. The proxy in effect is the account's own value when it is set, otherwise the global value. */
            proxy_set: boolean;
            /**
             * @description The first that holds, in this order: locked, balance_exhausted, quota_exhausted, breaker_open, half_open, cooling, low_balance, quota_tight, normal. An open breaker whose open_until is not later than snapshot_at counts as half_open; the breaker object still gives the stored record (state open and the original open_until).
             * @enum {unknown}
             */
            state: "locked" | "balance_exhausted" | "quota_exhausted" | "breaker_open" | "half_open" | "cooling" | "low_balance" | "quota_tight" | "normal";
            /**
             * @description Why the account is in state; null in state normal. The cooling reasons rate_limit, quota, source_dead, translation and model_unserved are the account cooldown reason words, any other word is other.
             * @enum {unknown}
             */
            state_reason: "rate_limit" | "quota" | "source_dead" | "translation" | "model_unserved" | "other" | "credential_locked" | "breaker" | "balance_low" | "balance_exhausted" | "quota_tight" | "quota_window" | null;
            /**
             * Format: date-time
             * @description When the state is expected to end; null when unknown or not applicable. For breaker_open it is the breaker's open_until, which is later than snapshot_at; a breaker whose open_until is not later than snapshot_at is reported as half_open with null.
             */
            recovers_at: string | null;
            /** @description Whether the account can serve at least one model now: not locked, account and model cooldowns over, and the breaker not shut. Quota and balance windows do not change it. */
            callable: boolean;
            /** @description Locked, balance exhausted, or balance low. */
            needs_person: boolean;
            /** @description Whether the adapter implements quota restoration. */
            can_restore_quota: boolean;
        };
        Discovery: {
            /** @description The good list in upstream spelling and order; null when there is none under the current list identity. */
            models: string[] | null;
            /** Format: date-time */
            fetched_at: string | null;
            /** Format: date-time */
            attempted_at: string | null;
            /** @description The category of the latest failed discovery; null after a success or before the first discovery. No error text is given. */
            last_error: null | ("timeout" | "internal" | "connection" | "redirect" | "http_status" | "invalid_response" | "empty" | "no_valid_names");
            last_error_status: number | null;
        };
        RefreshModels: {
            account: string;
            /** @enum {unknown} */
            result: "succeeded" | "failed";
            discovery: components["schemas"]["Discovery"];
        };
        /**
         * Format: date-time
         * @description RFC 3339 UTC with exactly nine fractional digits.
         */
        Instant: string;
        /** @description A duration in the Go duration notation, for example 1m0s, 5m0s or 0s. */
        Duration: string;
        Status: {
            /** @description The binary version, as printed by godwit version. */
            version: string;
            /** @description The identity of this process run, the same value as the process_start of the call records it writes. It is not the start of a call. */
            process_start: components["schemas"]["Instant"];
            /** @description The instant of this read, taken once per request. The call counts, the account counts and models_without_callable are all evaluated at it. */
            snapshot_at: components["schemas"]["Instant"];
            /** @description Calls that have started and not ended and are not queued: those whose phase is waiting (between rounds, waiting for a quota to be restored, or paused while a continuation is pending) and those whose phase is attempting (a call in no wait stage, including the time before the first attempt and between attempts). The detail behind this number is GET /admin/v1/calls?segment=running without any other filter: the rows whose phase is waiting or attempting, read across all pages (each page is a separate read, so rows can repeat or be missed between pages while calls change; the total is the count before paging). At one instant and for one set of registrations, in_flight plus queued equals the total of that list before paging, and the total of the same request with phase=in_flight equals in_flight. The two requests are separate reads: calls may end, start or change phase between them, so a difference across them is not a counting error. Counted by call stage, not by the admission figures of accounts (accounts[].admission); the two are not added or compared. */
            in_flight: number;
            /** @description Calls that have started and not ended and are waiting for an admission slot, a request-rate reservation or a slot under the concurrency limit of their project, that is, the calls whose phase is queued. The detail behind this number is the rows of GET /admin/v1/calls?segment=running without any other filter whose phase is queued, read across all pages. At one instant and for one set of registrations the number of those rows equals queued, the total of the same request with phase=queued equals queued, and queued plus in_flight equals the total before paging. The two requests are separate reads, so a difference across them is not a counting error. Counted by call stage, not by account admission (accounts[].admission); the two are not added or compared. */
            queued: number;
            /** @description Counts from the same projection as the accounts route at snapshot_at: total is the number of accounts that are not templates, callable how many of them are callable, needs_person the ids of those whose needs_person is true, in ascending order. */
            accounts: {
                total: number;
                callable: number;
                needs_person: string[];
            };
            /** @description Models that no callable account serves now, in the spelling that the model list uses, in ascending order. The set differs from the model list: it includes models of accounts that cannot be reached by the chat protocol or are not callable, and it is not narrowed by caller; the two are not compared item by item. */
            models_without_callable: string[];
            /** @description The non-empty project labels of the callers that have a call in flight now in any phase, each once, in ascending UTF-8 byte order; calls whose caller has no project add nothing. The detail behind this list is rows[].project of GET /admin/v1/calls?segment=running without any other filter, read across all pages: at one instant and for one set of registrations the distinct non-empty values, sorted, are this list. The two requests are separate reads, so a difference across them is not a counting error. */
            running_projects: string[];
            /** @description The result of the latest reload request, that is the latest POST /admin/v1/reload, and the instant its catch-up finished; not the latest catch-up. Catch-ups that account writes trigger and the automatic ones at start, on event overflow and on a lost directory do not change it. A request that timed out still updates it when its catch-up finishes. Null when no reload request has run. The instant is a record time with exactly three fractional digits. */
            last_reload: components["schemas"]["LastReload"] | null;
        };
        LastReload: {
            results: components["schemas"]["ReloadSource"][];
            watch_errors: string[];
            /** Format: date-time */
            at: string;
        };
        FailureRule: {
            retry: boolean;
            count: boolean;
            /** @description unlimited or a non-negative integer written as a string. */
            max_failures: string;
        };
        /** @description The static parameters of a failure mode after one level of inheritance, written as in the policies section of the configuration file. A field the mode leaves unset is null; an explicit zero is given as written. Calls take the values they do not set from the call kind. */
        PolicyTable: {
            retry_budget: string | null;
            max_rounds: string | null;
            backoff_base: components["schemas"]["Duration"] | null;
            backoff_max: components["schemas"]["Duration"] | null;
            /** @description stall, meaning the stall window, or a duration. */
            round_wait_max: components["schemas"]["Duration"] | "stall" | null;
            stall: components["schemas"]["Duration"] | null;
            /** @description none, meaning no deadline, or a duration. */
            deadline: components["schemas"]["Duration"] | "none" | null;
            fallback: boolean | null;
            /**
             * @description end or wait.
             * @enum {unknown}
             */
            on_full: "end" | "wait" | null;
            pushback: components["schemas"]["FailureRule"] | null;
            unreached: components["schemas"]["FailureRule"] | null;
            transient: components["schemas"]["FailureRule"] | null;
            source_dead: components["schemas"]["FailureRule"] | null;
            request_rejected: components["schemas"]["FailureRule"] | null;
        };
        Config: {
            config_path: string;
            accounts_dir: string;
            listen: string;
            /** @description Per model, by name in ascending order. strategy is the selection strategy plugin, null when none is configured. fallback is the ordered fallback models, empty when none. policy is the default failure mode, standard when unset. policies is the allowed failure modes, null when unrestricted. The keys are those of the models section of the configuration file. */
            models: {
                model: string;
                strategy: string | null;
                fallback: string[];
                policy: string;
                policies: string[] | null;
            }[];
            /** @description Every failure mode by name in ascending order. base is the mode a custom mode derives from, null for standard and for modes that a plugin provides. plugin is the plugin that provides the mode, null for standard and custom modes. builtin is true for standard and for modes of built-in plugins, false for custom modes. Names are those of the policies section of the configuration file and of the X-Godwit-Policy header. */
            policies: {
                name: string;
                base: string | null;
                builtin: boolean;
                plugin: string | null;
                table: components["schemas"]["PolicyTable"];
            }[];
            /** @description Settings of the projects in force, by name in byte order. A project of the configuration file that sets none of its fields is not listed. origin is config for a project of the configuration file and store for a stored project. policy, deadline and models are null when not written; deadline none means the project explicitly sets no deadline. models is the list of models the project may use, as written and in the order written, compared by model key, case-insensitively; null means every model. max_concurrency, queue_limit and queue_wait_s (seconds) are null when not written and 0 when written as 0 (no limit). accounts is the list of account ids the project may use, compared byte for byte and case-sensitively, as written and in the order written, ids that name no account included; null means every account. */
            projects: {
                name: string;
                /** @enum {string} */
                origin: "config" | "store";
                policy: string | null;
                deadline: components["schemas"]["Duration"] | "none" | null;
                models: string[] | null;
                max_concurrency: number | null;
                queue_limit: number | null;
                queue_wait_s: number | null;
                accounts: string[] | null;
            }[];
            /** @description The caller keys that the authentication plugins list, by id in ascending order, equal ids in the order given. Never the key value. byok is the authorization of that key alone; it takes effect only when the global byok is also true. source is the plugin that lists it. origin is config for a key of the configuration file and store for a stored key. no_project is the effective setting for a call that names no project, personal for the personal project of the owner; null when the plugin does not report it. */
            keys: {
                id: string;
                /** @description The projects the key may act for, in ascending order. */
                projects: string[];
                byok: boolean;
                /** @enum {unknown} */
                no_project: "allow" | "reject" | "personal" | null;
                source: string;
                /** @enum {string} */
                origin: "config" | "store";
            }[];
            /** @description The enabled authentication plugins, in ascending order. */
            auth_plugins: string[];
            /** @description True when a key list was read. When false, keys is empty and keys_error says why. */
            keys_listed: boolean;
            /** @description True when every enabled authentication plugin lists its keys; false when a list is missing or could not be read. */
            keys_complete: boolean;
            /**
             * @description no_service: no plugin lists keys. interface_mismatch: the listing service has an unexpected form. failed: reading the list failed; no partial list is used. Null when keys_listed is true.
             * @enum {unknown}
             */
            keys_error: "no_service" | "interface_mismatch" | "failed" | null;
            /** @description Whether callers may bring their own upstream key at all; a key also needs its own byok in keys. */
            byok: boolean;
            /** @description True exactly when the global proxy setting is not empty, the literal direct included, as for proxy_set of an account. The address is never given. */
            proxy_set: boolean;
            forward_all_headers: boolean;
            expose_account_headers: boolean;
            records: {
                /** @description The detail retention limit of a call record in force. */
                detail_limit: number;
            };
            events: components["schemas"]["EventsConfig"];
        };
        /** @description The event settings in force, durations in the Go notation. */
        EventsConfig: {
            slow_first_token: {
                enabled: boolean;
                threshold: components["schemas"]["Duration"];
            };
            merge_gap: components["schemas"]["Duration"];
            /** @description Whether events cover calls that have not ended. */
            running: boolean;
            budget: {
                records: number;
                fragments: number;
                associations: number;
                summaries: number;
                inflight: number;
                detail_items: number;
                edges: number;
                hits: number;
                groups: number;
                output_bytes: number;
            };
        };
        Plugins: {
            /** @description The nine slots on the call path in path order, then the five slots beside it. A plugin that declares several slots appears in each. enabled tells whether the plugin is in the set in force. */
            slots: {
                /** @enum {unknown} */
                slot: "ingress" | "kind" | "auth" | "transform" | "cache" | "meter" | "strategy" | "upstream" | "translator" | "policy" | "observer" | "sink" | "store" | "api";
                on_path: boolean;
                /** @description The plugins of this slot, by id in ascending order. */
                plugins: {
                    id: string;
                    builtin: boolean;
                    enabled: boolean;
                }[];
            }[];
        };
        Pricing: {
            snapshot_at: components["schemas"]["SnapshotAt"];
            /** @description The ledger currency; every amount in micros counts millionths of it; never null here. */
            currency: string;
            /** @description The currency to show amounts in; null when display conversion is off. */
            display_currency: string | null;
            /** @description What one unit of currency is worth in display_currency at the instant of this answer, not at the time of the calls, so the same past cost can convert to another amount on another day while its micros never change. A plain decimal, rounded half away from zero to 12 significant digits, without an exponent or trailing zeros; null when display conversion is off. */
            display_rate: string | null;
            /**
             * @description config for a hand-written rate, live for a rate fetched online, its cache included, and builtin for the rate shipped with the program. The live and builtin rates are converted from the euro reference rates of the European Central Bank. When neither currency is USD the rate is divided out of two rates, and the first of builtin, live and config among their sources is given; null when display conversion is off.
             * @enum {unknown}
             */
            display_rate_source: "config" | "live" | "builtin" | null;
            /**
             * Format: date-time
             * @description UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank publication date, the earlier date of two rates; it is not an exact publication instant, and displays should extract the UTC date; null for config, and null when display conversion is off.
             */
            display_rate_at: string | null;
            /** @description Whether the rate may be out of date. True for builtin and more than 24 hours after the last successful fetch, false for config, true when either of two rates is; null when display conversion is off. */
            display_rate_stale: boolean | null;
            /** @description The table new calls are priced with. It changes only with the ledger currency, the prices or the exchange rates that went into them, not with display_rate or a refetch of the same data. */
            price_version: string;
            /** @description Names the content of the catalog of published prices. */
            catalog_version: string;
            /**
             * @description live for a catalog fetched online, its cache included, and builtin for the one shipped with the program.
             * @enum {string}
             */
            catalog_source: "live" | "builtin";
            /**
             * Format: date-time
             * @description When the catalog was fetched; for builtin, when the shipped copy was.
             */
            catalog_fetched_at: string;
            /** @description True for builtin and more than 48 hours after the last successful fetch. */
            catalog_stale: boolean;
            /**
             * Format: date-time
             * @description The latest failed fetch of the catalog; null without one.
             */
            catalog_last_error_at: string | null;
            /**
             * Format: date-time
             * @description The latest failed fetch of the exchange rates; null without one.
             */
            fx_last_error_at: string | null;
            /** @description The exchange rates that went into the prices of this table, ascending by currency; [] when none was needed. They stay as they were when the table was built, while display_rate is the rate of this answer. No other rate is given. */
            conversion_rates: components["schemas"]["PricingRate"][];
            cost_log: components["schemas"]["PricingCostLog"];
            /** @description Every model that accounts other than templates serve now, discovered ones included, by upstream model name in ascending order. */
            models: components["schemas"]["PricingModel"][];
            /** @description Accounts that the pricing configuration or a setting made in the console names and that do not exist now, in ascending order. */
            unmatched_accounts: string[];
            /** @description Every setting made in the console, as it was saved, by account and then model with the settings for all accounts first; [] without any; null when the pricing plugin takes no settings. */
            overrides: components["schemas"]["PriceOverride"][] | null;
            /** @description The accounts whose official price rate is not 1 or was set in the console, in ascending order; [] when the pricing plugin takes no settings. */
            account_rates: components["schemas"]["AccountRate"][];
        };
        PricingRate: {
            currency: string;
            /** @description What one USD is worth in this currency, a plain decimal without an exponent or trailing zeros. */
            rate: string;
            /**
             * @description As display_rate_source, the live and builtin rates converted from the euro reference rates of the European Central Bank.
             * @enum {string}
             */
            rate_source: "config" | "live" | "builtin";
            /**
             * Format: date-time
             * @description As display_rate_at; null for config.
             */
            rate_at: string | null;
        };
        /** @description The state of the cost log, a file kept for checking bills. No route reads costs from it. */
        PricingCostLog: {
            /**
             * @description memory keeps no cost log; the amounts of calls do not depend on it.
             * @enum {string}
             */
            storage: "file" | "memory";
            write_errors: number;
            /** @description Lines given up because the queue was full. */
            dropped: number;
            /**
             * Format: date-time
             * @description The latest failed write; null without one.
             */
            last_error_at: string | null;
        };
        PricingModel: {
            upstream_model: string;
            /** @description The price behind list_cost_micros, in millionths of the ledger currency per million tokens; null without one. */
            list_price: components["schemas"]["Price"] | null;
            /**
             * @description model_default for a price written for all accounts, catalog for the official catalog; null when list_price is null or the pricing plugin takes no settings.
             * @enum {unknown}
             */
            list_price_source: "model_default" | "catalog" | null;
            /**
             * @description Where a model_default list price is written, config for the configuration file and store for the console; null when list_price_source is catalog or null.
             * @enum {unknown}
             */
            list_price_origin: "config" | "store" | null;
            /** @description The accounts that serve the model, in ascending order. */
            accounts: components["schemas"]["PricingAccount"][];
        };
        PricingAccount: {
            account: string;
            /** @description The price behind cost_micros on this account, in millionths of the ledger currency per million tokens; null without one. */
            price: components["schemas"]["Price"] | null;
            /**
             * @description As price_source of an attempt; null exactly when price is null.
             * @enum {unknown}
             */
            price_source: "account_model" | "account_default" | "model_default" | "catalog" | "highest_known" | null;
            /**
             * @description Where the price is written when price_source is account_model, account_default or model_default, config for the configuration file and store for the console. Null when price_source is catalog, highest_known or null, and when the pricing plugin takes no settings; a catalog price stays null under a rate set in the console, whose origin is in account_rates.
             * @enum {unknown}
             */
            price_origin: "config" | "store" | null;
            /** @description Whether the account serves the model by discovery and not by its configuration. */
            discovered: boolean;
        };
        /** @description Prices per million tokens, in millionths of the ledger currency. A written 0 is a price; a missing price is null and never 0. */
        Price: {
            input: number;
            output: number;
            cache_read: number;
            /** @description Cache writes that the upstream does not report as kept for one hour. */
            cache_write: number;
            /** @description Cache writes kept for one hour. */
            cache_write_1h: number;
            /** @description Prices for larger requests, ascending by above; [] without tiers. */
            tiers: components["schemas"]["PriceTier"][];
        };
        PriceTier: {
            /** @description The tier prices the whole request when its input, cache read and cache write tokens together exceed this number; the highest such tier applies. */
            above: number;
            input: number;
            output: number;
            cache_read: number;
            /** @description Cache writes that the upstream does not report as kept for one hour. */
            cache_write: number;
            /** @description Cache writes kept for one hour. */
            cache_write_1h: number;
        };
        /** @description One setting made in the console. */
        PriceOverride: {
            /** @description Null for a price of all accounts. */
            account: string | null;
            /** @description The model name as it was written, "*" for every model of the account; null for a price rate. */
            upstream_model: string | null;
            /** @description Prices per million tokens as they were saved, in millionths of currency and not of the ledger currency; null for a price rate. */
            price: {
                /** @description The currency of every amount in this object. */
                currency: string;
                input: number;
                output: number;
                cache_read: number;
                cache_write: number;
                cache_write_1h: number;
                tiers: components["schemas"]["PriceTier"][];
            } | null;
            /** @description What the official prices are multiplied by for this account, a plain decimal without trailing zeros and without a currency; null for a price. */
            price_rate: string | null;
            /** @description Send it back as expected_revision. Every change gives a new one that was never used before. */
            revision: number;
            /** Format: date-time */
            updated_at: string;
            /**
             * @description not_convertible when the price cannot be converted to the ledger currency now and so is not in force; null otherwise.
             * @enum {unknown}
             */
            problem: "not_convertible" | null;
        };
        AccountRate: {
            account: string;
            /** @description What the official prices are multiplied by for this account, a plain decimal without trailing zeros and without a currency. */
            price_rate: string;
            /**
             * @description config for the configuration file, store for the console.
             * @enum {string}
             */
            origin: "config" | "store";
        };
        SetPriceOverrideRequest: {
            /** @description An account other than a template; absent for a price of all accounts. */
            account?: string;
            /** @description The upstream model name, compared in any letter case, at most 256 bytes without control characters; spaces around it are dropped. "*" for every model of the account. Absent for a price rate. */
            upstream_model?: string;
            /** @description Whole numbers, prices per million tokens in millionths of currency; 0 is free. Not together with price_rate. */
            price?: {
                /** @description The currency of every amount in this object. */
                currency: string;
                input: number;
                output: number;
                cache_read: number;
                cache_write: number;
                /** @description Absent for twice input when the model name contains claude and cache_write is above 0, and for cache_write otherwise. */
                cache_write_1h?: number;
                /** @description Prices for larger requests, strictly ascending by above; absent for none. */
                tiers?: {
                    /** @description As above of a price tier, in tokens. */
                    above: number;
                    input: number;
                    output: number;
                    cache_read: number;
                    cache_write: number;
                    cache_write_1h?: number;
                }[];
            };
            /** @description What the official prices are multiplied by for the account, from 0 to 1000 with at most three decimal places. Not together with price. */
            price_rate?: string;
            /** @description The revision the change is based on; null when the target had no setting. */
            expected_revision: number | null;
        };
        DeletePriceOverrideRequest: {
            /** @description As in SetPriceOverrideRequest, except that the account need not exist. */
            account?: string;
            /** @description As in SetPriceOverrideRequest. */
            upstream_model?: string;
            /** @description The revision the change is based on; null always gives revision_conflict for a setting that exists. */
            expected_revision: number | null;
        };
        PriceOverrideResult: {
            /** @description The new revision of the setting; null after it was cleared. */
            revision: number | null;
            /** @description The table that calls arriving after this answer are priced with. */
            price_version: string;
        };
        CapabilitiesActor: {
            id: string;
            username: string;
            /** @enum {string} */
            role: "admin" | "member";
        };
        /** @description Read-only feature availability derived from the same projections as plugins and config. */
        CapabilitiesFeatures: {
            ledger: boolean;
            events: boolean;
            team: boolean;
            pricing: boolean;
            budgets: boolean;
        };
        /** @enum {string} */
        CapabilitiesPermission: "accounts.manage" | "accounts.read_all" | "auth.change_own_password" | "auth.manage_own_tokens" | "budgets.manage" | "budgets.read_all" | "budgets.read_own" | "calls.read_all" | "calls.read_own" | "gateway.read" | "gateway.reload" | "keys.manage_all" | "keys.manage_own" | "pricing.manage" | "projects.manage" | "projects.read_all" | "projects.read_own" | "sources.read_scoped" | "team.manage";
        CapabilitiesUninitialized: {
            /** @constant */
            initialized: false;
        };
        CapabilitiesAuthenticated: {
            /** @constant */
            initialized: true;
            /** @constant */
            authenticated: true;
            must_change_password: boolean;
            actor: components["schemas"]["CapabilitiesActor"] | null;
            features: components["schemas"]["CapabilitiesFeatures"] | Record<string, never>;
            /** @description Effective permissions for the current credential in ascending order. */
            permissions: components["schemas"]["CapabilitiesPermission"][];
        };
        Capabilities: components["schemas"]["CapabilitiesUninitialized"] | components["schemas"]["CapabilitiesAuthenticated"];
        Counters: {
            counters: {
                /** @description A plugin slot name as in plugins: ingress, kind, auth, transform, cache, meter, strategy, upstream, translator, policy, observer, sink, store or api; runtime for plugin set application; or the name of a host component such as engine or watcher. */
                slot: string;
                plugin: string;
                event: string;
                count: number;
            }[];
        };
        ClearCooldown: {
            account: string;
            cleared: {
                account_cooldown: boolean;
                model_cooldowns: number;
            };
            remaining: {
                credential_locked: boolean;
                /** @enum {unknown} */
                breaker: "closed" | "open" | "half_open";
                /** Format: date-time */
                breaker_open_until: string | null;
            };
        };
        ResetBreaker: {
            account: string;
            /** @description True exactly when the breaker was open; the next call given to the account then tries it. It does not say that the account has recovered. */
            reset: boolean;
            /** @description The breaker after the operation, as in the list of accounts; still open when reset is true. */
            breaker: components["schemas"]["Breaker"];
        };
        Restore: {
            account: string;
            /** @enum {unknown} */
            result: "restored" | "not_restored" | "discarded" | "uncertain" | "adapter_error" | "panic" | "timeout";
            /** @description The quota reading after a restoration, normalized at the instant the answer is built: a window whose resets_at is not later than that instant has used_percent 0 and resets_at null, the same rule as the quota of accounts at its snapshot_at. Null unless result is restored. */
            quota: components["schemas"]["Quota"] | null;
        } & unknown;
        ReloadSource: {
            source: string;
            /** @enum {unknown} */
            result: "applied" | "invalid" | "refused" | "skipped" | "failed";
            /** @description Null unless result is invalid. For an invalid account file it is `account file is invalid`. For the configuration file it is one phrase of the closed list at the end of this text, followed by ` (line N)` when the file has an offending line the phrase can carry; N is a line number of the file, counted from 1 the way the YAML reader counts, so that besides LF, CR LF and CR the characters NEL, LS and PS also end a line. Nothing the file says, no path and no directory name ever appears in it; the file the reason belongs to is the source field. A change of `listen`, `data_dir` or `admin` is `listen, data_dir and admin changes require a restart`. The closed list is `no YAML document`, `more than one YAML document`, `YAML syntax error` (no line), `unknown field` (line), `wrong value type` (line), `duplicate key` (line), `plugin entry is empty` (line), `plugin config is invalid`, `model list entry is empty`, `model table is invalid`, `policy table is invalid`, `records is invalid` (line when the error names one), `events is invalid` (line when the error names one), `projects is invalid` (line), `admin.trusted_proxies is invalid` (line when the error names one), `admin.secret_env has been removed`, `admin.state_dir is required`, `admin.state_dir is invalid`, `proxy is invalid`, `listen is invalid`, `data_dir is required`, `data_dir is invalid`, `shutdown_wait is invalid`, `project name is already used by a stored project`, `static key id is already used by a stored key`, and, for an error none of them covers, `configuration file is invalid`. */
            reason: string | null;
        };
        Reload: {
            results: components["schemas"]["ReloadSource"][];
            watch_errors: string[];
        };
        Error: {
            error: {
                /** @enum {unknown} */
                code: "bad_request" | "template_account" | "restore_unsupported" | "unauthorized" | "invalid_current_password" | "cross_origin" | "remote_disabled" | "insecure_transport" | "banned" | "forbidden" | "password_change_required" | "browser_session_required" | "not_found" | "account_not_found" | "method_not_allowed" | "generation_changed" | "restore_in_progress" | "already_initialized" | "last_admin_protected" | "internal_error" | "reload_unavailable" | "restore_unavailable" | "reload_timeout" | "invalid_account" | "adapter_unavailable" | "unknown_preset" | "account_exists" | "account_changed" | "account_refused" | "account_write_failed" | "login_session_not_found" | "login_in_progress" | "login_sessions_full" | "login_upstream_failed" | "discovery_unsupported" | "discovery_in_progress" | "discovery_unavailable" | "call_not_found" | "event_not_found" | "ledger_unavailable" | "ledger_not_ready" | "ledger_failed" | "pricing_unavailable" | "admin_uninitialized" | "auth_busy" | "name_conflict" | "config_read_only" | "user_not_disabled" | "key_not_active" | "key_limit_exceeded" | "rate_limited" | "key_depth_exceeded" | "invalid_scope" | "budgets_unavailable" | "too_many_budgets" | "price_not_convertible" | "revision_conflict" | "too_many_overrides" | "live_streams_full" | "live_unavailable";
                message: string;
            };
        };
        WriteResult: {
            account: string;
            /** @constant */
            result: "applied";
            reload: components["schemas"]["Reload"];
        };
        /** @description Public presets include qwen (DashScope international), qwen-cn (China), qwen-token-plan (token-plan.maas.qianwenaiapi.com), and bailian-token-plan (token-plan.cn-beijing.maas.aliyuncs.com). All four use openai-compat with /compatible-mode/v1 under HTTPS and no quota plan setting. Token Plan behavior is aligned with the reference implementation, not live-tested. */
        Presets: {
            presets: {
                id: string;
                adapter: string;
                description: string;
                settings: {
                    [key: string]: unknown;
                };
                /**
                 * @description key means an API key is stored, device_code means a device-code login.
                 * @enum {unknown}
                 */
                auth: "key" | "device_code";
                /**
                 * @description quota means the account reports quota windows, balance means it reports a money balance, none means it reports neither.
                 * @enum {unknown}
                 */
                metering: "quota" | "balance" | "none";
                /** @description Model names the console may prefill; presets carry no models. */
                suggested_models: string[];
                top_up_url: string | null;
                /** @description Threshold below which the account counts as low on balance. */
                low_balance: {
                    amount: string;
                    currency: string;
                } | null;
                /**
                 * @description plan means a subscription plan, payg means pay as you go, login means a login flow.
                 * @enum {unknown}
                 */
                group: "plan" | "payg" | "login";
            }[];
        };
        CreateAccountRequest: {
            account: string;
            preset?: string;
            /** @description The account file as an open object. Optional top-level first_event_wait and event_gap_wait are whole seconds from 1 to 3600 (stream watchdog waits before the first progress event and between progress events); null means unset, and template accounts may write them. An invalid value is refused with 400 invalid_account and message "first_event_wait: invalid" or "event_gap_wait: invalid"; when both are invalid the message names first_event_wait. Optional source_tags is a list of different tags, each 1 to 64 lowercase letters, digits, _ or - and starting with a letter or digit; an invalid list is refused with 400 invalid_account and message "source_tags: invalid", a non-empty list on a template account with "source_tags: forbidden for template". */
            definition: {
                [key: string]: unknown;
            };
        };
        UpdateAccountRequest: {
            account: string;
            /** @description A merge patch over the stored account file. Setting first_event_wait or event_gap_wait (whole seconds from 1 to 3600) changes that stream watchdog wait; null removes the written value so the call kind default applies again. An invalid value is refused with 400 invalid_account and message "first_event_wait: invalid" or "event_gap_wait: invalid". source_tags replaces the whole list and null removes it; the rules and messages are those of accounts/create. */
            patch: {
                [key: string]: unknown;
            };
        };
        DeleteAccountRequest: {
            account: string;
        };
        /** @description models may be omitted; the server then writes auto_models true when the request has neither a non-empty models nor auto_models. An explicit null auto_models or exclude_models is accepted as omitted and does not trigger that default. */
        CodexLoginRequest: {
            account: string;
            models?: (string | {
                name: string;
                alias: string;
            })[] | null;
            auto_models?: boolean | null;
            exclude_models?: string[] | null;
            proxy?: string;
            settings?: {
                [key: string]: unknown;
            };
        };
        CodexReloginRequest: {
            account: string;
        };
        LoginSessionRequest: {
            session: string;
        };
        CodexLoginStarted: {
            session: string;
            verification_url: string;
            user_code: string;
            /** Format: date-time */
            expires_at: string;
        };
        CodexLoginStatus: {
            session: string;
            account: string;
            /** @enum {unknown} */
            status: "pending" | "writing" | "done" | "failed" | "expired" | "cancelled";
            plan_type?: string;
            /** @enum {unknown} */
            error?: "denied" | "token_exchange_failed" | "upstream_failed" | "account_exists" | "account_changed" | "account_refused" | "invalid_account" | "adapter_unavailable" | "account_write_failed" | "write_uncertain" | "internal_error" | "account_mismatch";
        } & (unknown & unknown);
        /** @description The window actually used, left-closed and right-open. from and to keep nanosecond precision and are not rounded; a window entirely before the coverage of the ledger has from later than to and clipped true. requested_from is null when no time parameter was given or period is all; without time parameters the seven-day default start still counts as the requested start for clipped. For segment=running both ends are the answer instant, period and requested_from are null and clipped is false. */
        CallsWindow: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** Format: date-time */
            requested_from: string | null;
            period: string | null;
            clipped: boolean;
        };
        /** @description The time one account spent in one channel during an event. ended_at is null while the span is open. */
        EventAccountSpan: {
            account: string;
            /** @enum {unknown} */
            channel: "cooldown" | "breaker" | "credential";
            /** Format: date-time */
            started_at: string;
            /** Format: date-time */
            ended_at: string | null;
        };
        PoolEvent: {
            id: string;
            /** @enum {unknown} */
            kind: "quota_exhausted" | "rate_limited" | "upstream_down" | "credential_locked" | "slow_first_token";
            /** Format: date-time */
            started_at: string;
            /**
             * Format: date-time
             * @description null while the event is in progress.
             */
            ended_at: string | null;
            accounts: string[];
            models: string[];
            /** @description Empty for slow_first_token. */
            account_spans: components["schemas"]["EventAccountSpan"][];
            policies: string[];
            /** @description Project names of the affected calls; calls without a project are not listed here. */
            projects: string[];
            affected_calls: number;
            /** @enum {unknown} */
            recovery: "over" | "open" | "person";
            /**
             * Format: date-time
             * @description Only when recovery is open.
             */
            recovers_at: string | null;
        };
        /** @description Query parameter names and values, as text, that select the calls of this group in GET /admin/v1/calls. */
        EventImpactFilter: {
            event: string;
            /** @enum {unknown} */
            event_impact: "absorbed" | "waited" | "unsaved" | "other" | "moved" | "still_waiting";
            project: string;
            policy: string;
            code?: string;
            /** @enum {unknown} */
            code_missing?: "true";
            /** @enum {unknown} */
            period?: "all";
            /** @enum {unknown} */
            segment?: "running";
        };
        EventImpactGroup: {
            /** @description none for calls without a project. */
            project: string;
            /** @enum {unknown} */
            impact: "absorbed" | "waited" | "unsaved" | "other" | "moved" | "still_waiting";
            code: string | null;
            policy: string;
            calls: number;
            filter: components["schemas"]["EventImpactFilter"];
        };
        EventTotals: {
            absorbed: number;
            waited: number;
            unsaved: number;
            other: number;
            moved: number;
            still_waiting: number;
            affected_calls: number;
        };
        EventsAnswer: {
            snapshot_at: components["schemas"]["SnapshotAt"];
            window: components["schemas"]["CallsWindow"];
            partial: boolean;
            events_config: components["schemas"]["EventsConfig"];
            total: number;
            offset: number;
            limit: number;
            events: components["schemas"]["PoolEvent"][];
        };
        EventDetail: {
            snapshot_at: components["schemas"]["SnapshotAt"];
            window: components["schemas"]["CallsWindow"];
            partial: boolean;
            events_config: components["schemas"]["EventsConfig"];
            event: components["schemas"]["PoolEvent"];
            impacts: components["schemas"]["EventImpactGroup"][];
            totals: components["schemas"]["EventTotals"];
        };
        /** @description unit is looked up by call_kind among the measures declared by the plugins in force at answer time, null when none matches. */
        UsageValue: {
            value: number;
            unit: string | null;
            /** @enum {unknown} */
            source: "measured" | "estimated" | "unavailable";
        };
        CallEvent: {
            id: string;
            impact: string;
        };
        CallLastFailure: {
            account: string | null;
            model: string | null;
            status: number | null;
            /** @enum {unknown} */
            category: "transient" | "source_dead" | "request_rejected" | "result_invalid" | null;
            marks: ("pushback" | "unreached" | "skip_adapter" | "empty_reply" | "refused")[];
            /** Format: date-time */
            at: string | null;
        };
        /** @description reason is the closed cooldown reason vocabulary shared with accounts[].state_reason: the five reason words rate_limit, quota, source_dead, translation and model_unserved, any other recorded word is other. */
        CallCooldown: {
            /** @enum {unknown} */
            scope: "account" | "model" | "until_credential_change";
            model: string | null;
            /** @enum {unknown} */
            reason: "rate_limit" | "quota" | "source_dead" | "translation" | "model_unserved" | "other";
            /** Format: date-time */
            until: string | null;
        };
        CallEffect: {
            cooldown: components["schemas"]["CallCooldown"] | null;
            /** @enum {unknown} */
            breaker: "opened" | "closed" | "probe_returned" | null;
        };
        /** @description Adjacent retained attempts merge when account, candidate model, upstream status, category, mark set, effect kind and next step all agree and their sequence numbers are consecutive. from is the start of the first and to the start of the last merged attempt; to is not a completion time. An unfinished attempt has null status, category and next and is never merged. */
        CallPathAttempt: {
            /** @constant */
            kind: "attempt";
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            count: number;
            account: string | null;
            model: string | null;
            status: number | null;
            /** @enum {unknown} */
            category: "transient" | "source_dead" | "request_rejected" | "result_invalid" | null;
            marks: ("pushback" | "unreached" | "skip_adapter" | "empty_reply" | "refused")[];
            effect: components["schemas"]["CallEffect"] | null;
            /** @enum {unknown} */
            next: "answered" | "sub_attempt" | "continued" | "next_candidate" | "new_round" | "ended" | null;
        };
        CallPathWait: {
            /** @constant */
            kind: "wait";
            /** @enum {unknown} */
            stage: "admission" | "rpm" | "round" | "quota_restore" | "continuation" | "project";
            account: string | null;
            /** Format: date-time */
            start: string;
            duration_ms: number | null;
        };
        CallPathSkip: {
            /** @constant */
            kind: "skip";
            round: number;
            /** @enum {unknown} */
            reason: "cooling" | "model_cooling" | "credential_locked" | "breaker_open" | "breaker_probing" | "adapter_skipped" | "adapter_missing" | "adapter_failed" | "translator_missing" | "queue_full" | "queue_wait" | "rpm" | "removed" | "unusable" | "breaker_gate";
            cause: string | null;
            /** Format: date-time */
            until: string | null;
            count: number;
            accounts: string[];
        };
        CallPathItem: components["schemas"]["CallPathAttempt"] | components["schemas"]["CallPathWait"] | components["schemas"]["CallPathSkip"];
        CallFields: {
            id: string;
            /**
             * Format: date-time
             * @description The start instant of the process that made the call, nine fractional digits; id@process_start addresses the same record in calls/{id}.
             */
            process_start: string;
            /** Format: date-time */
            started_at: string;
            /**
             * Format: date-time
             * @description null for a call in flight.
             */
            ended_at: string | null;
            project: string | null;
            declared_project: string | null;
            key_id: string | null;
            session: string | null;
            call_kind: string | null;
            protocol: string | null;
            ingress: string | null;
            stream: boolean;
            cache_hit: boolean;
            direct_key: boolean;
            /** @description The requested model as written by the caller. */
            model: string | null;
            served_model: string | null;
            policy: string | null;
            /** @enum {unknown} */
            policy_source: "header" | "model" | "standard" | "project" | null;
            deadline_s: number | null;
            /** @enum {unknown} */
            deadline_source: "header" | "policy" | "kind" | "project" | null;
            /** @enum {unknown} */
            outcome: "success" | "request_rejected" | "refused" | "result_invalid" | "exhausted" | "deadline_exceeded" | "stalled" | "internal_error" | "canceled" | null;
            /** @enum {unknown} */
            reason: "retry_exhausted" | "no_sources" | null;
            code: string | null;
            /** @enum {unknown} */
            stop: "answered" | "cache_hit" | "refused" | "final_failure" | "failure_limit" | "retry_budget" | "round_limit" | "admission_full" | "adapter_full" | "wait_too_long" | "no_candidates" | "unsupported" | "deadline" | "stalled" | "caller_gone" | "internal_error" | null;
            status: number | null;
            /**
             * @description first_try, recovered, not_recovered, other or undetermined for a finished call; null for a call in flight.
             * @enum {unknown}
             */
            segment: "first_try" | "recovered" | "not_recovered" | "other" | "undetermined" | null;
            attempts: number;
            failed_attempts: number;
            /** @description Failed attempts of a successful call that the gateway absorbed; 0 for other finished outcomes, null in flight. */
            blocked_failures: number | null;
            switches: number;
            queued_ms: number;
            waited_ms: number;
            duration_ms: number;
            usage: {
                [key: string]: components["schemas"]["UsageValue"];
            };
            /** @description What all attempts of the call cost, an estimate from configured or published prices and not a bill. The cost of a set of attempts is 0 when no attempt of the set is metered; null when metered attempts exist and none of them has a price; otherwise the sum of the known costs, a lower bound when some metered attempt of the set has no price. null when pricing_status is null or exempt, 0 for no_usage. Never above 9007199254740991. */
            cost_micros: number | null;
            /** @description The cost of all attempts at list prices, by the same rule. The list price is the hand-written price of the model if there is one and the catalog price otherwise, without account prices and account rates. null when pricing_status is null or exempt. Whether it is complete is told by list_unpriced alone, not by pricing_status. */
            list_cost_micros: number | null;
            /** @description The part of cost_micros that failed attempts cost, by the same rule. An attempt is failed when it has a failure category, as in failed_attempts; attempts that were not retained count as failed. An attempt that ended in internal_error or was stopped without a failure category is not failed, so its cost is in cost_micros only. 0 when no failed attempt is metered; null when pricing_status is null or exempt. */
            failed_cost_micros: number | null;
            /** @description What the failures cost that the gateway absorbed. null when pricing_status is null or exempt; otherwise failed_cost_micros when outcome is success and 0 for every other outcome. It is a part of failed_cost_micros, which is a part of cost_micros; the three are never to be added up. */
            blocked_cost_micros: number | null;
            /**
             * @description The first that holds, from the top. null for a call in flight or while pricing is not enabled; exempt for a cache hit or a direct key; no_usage without any metered usage; null with usage but without a usable cost record, that is when pricing was not enabled then, when the record or the cost of a retained metered attempt was lost, or when its currency is not the present ledger currency; unpriced when at least one metered attempt has no price; priced otherwise.
             * @enum {unknown}
             */
            pricing_status: "priced" | "unpriced" | "no_usage" | "exempt" | null;
            /** @description Whether a metered attempt has no list price; list_cost_micros is then null or a lower bound. null when pricing_status is null or exempt. An account price without a list price gives priced with list_unpriced true. */
            list_unpriced: boolean | null;
            /** @description null only for a call in flight without detail (no observer plugin). */
            attempt_path: components["schemas"]["CallPathItem"][] | null;
            account: string | null;
            /** @description The pool events this call belongs to, each with its impact. Computed only by GET /admin/v1/calls/{id} and by GET /admin/v1/calls with event or event_impact; elsewhere null, meaning not computed. [] means the call belongs to no event. In a computed answer null means it cannot be determined, for a call in flight without detail, for a call in flight while events.running is false or the ledger is not enabled or not ready, and for a finished call recorded without a failure mode. */
            events: components["schemas"]["CallEvent"][] | null;
            /**
             * @description Only for calls in flight.
             * @enum {unknown}
             */
            phase: "queued" | "waiting" | "attempting" | null;
            /** @enum {unknown} */
            stage: "admission" | "rpm" | "round" | "quota_restore" | "continuation" | "project" | null;
            phase_ms: number | null;
            /** Format: date-time */
            next_attempt_at: string | null;
            last_failure: components["schemas"]["CallLastFailure"] | null;
        };
        CallRow: components["schemas"]["CallFields"];
        CallsAnswer: {
            snapshot_at: components["schemas"]["SnapshotAt"];
            /** @description The ledger currency; every amount in micros counts millionths of it; null when pricing is not enabled. */
            currency: string | null;
            /** @description The currency to show amounts in; null when display conversion is off or pricing is not enabled. */
            display_currency: string | null;
            /** @description What one unit of currency is worth in display_currency at the instant of this answer, not at the time of the calls, so the same past cost can convert to another amount on another day while its micros never change. A plain decimal, rounded half away from zero to 12 significant digits, without an exponent or trailing zeros; null when display conversion is off or pricing is not enabled. */
            display_rate: string | null;
            /**
             * @description config for a hand-written rate, live for a rate fetched online, its cache included, and builtin for the rate shipped with the program. The live and builtin rates are converted from the euro reference rates of the European Central Bank. When neither currency is USD the rate is divided out of two rates, and the first of builtin, live and config among their sources is given; null when display conversion is off or pricing is not enabled.
             * @enum {unknown}
             */
            display_rate_source: "config" | "live" | "builtin" | null;
            /**
             * Format: date-time
             * @description UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank publication date, the earlier date of two rates; it is not an exact publication instant, and displays should extract the UTC date; null for config, and null when display conversion is off or pricing is not enabled.
             */
            display_rate_at: string | null;
            /** @description Whether the rate may be out of date. True for builtin and more than 24 hours after the last successful fetch, false for config, true when either of two rates is; null when display conversion is off or pricing is not enabled. */
            display_rate_stale: boolean | null;
            window: components["schemas"]["CallsWindow"];
            total: number;
            offset: number;
            limit: number;
            rows: components["schemas"]["CallRow"][];
        };
        /** @description The five result segments; their sum is the number of calls of the object that carries them. */
        StatsSegments: {
            first_try: number;
            recovered: number;
            not_recovered: number;
            other: number;
            undetermined: number;
        };
        StatsCounts: {
            [key: string]: number;
        };
        /** @description value is the sum over the calls of the group. unit is the unit that the call kind of each call contributing to this measure declares for the measure name, as the call list does; null when a contributing call kind no longer declares it or the contributing call kinds disagree. source is estimated if any addend is estimated, otherwise measured if any is measured, otherwise unavailable. */
        StatsUsageValue: {
            value: number;
            unit: string | null;
            /** @enum {unknown} */
            source: "measured" | "estimated" | "unavailable";
        };
        /** @description count, total_ms and max_ms cover every wait of the stage, kept or summarised. median_ms and p95_ms come from the kept waits only and are null when none of them was kept. */
        StatsWait: {
            count: number;
            total_ms: number;
            median_ms: number | null;
            p95_ms: number | null;
            max_ms: number;
        };
        /** @description The calls that ended in [from, to); to is from plus bucket_ms. The first and last bucket may reach beyond the window. */
        StatsBucket: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            calls: number;
            segments: components["schemas"]["StatsSegments"];
            /** @description The sum over the calls of the bucket, as in the object that carries the bucket. A bucket has no counts; the counts of that object tell whether its sums are complete. */
            cost_micros: number | null;
            /** @description The same sum of list_cost_micros. */
            list_cost_micros: number | null;
        };
        /** @description In a group by account, adapter or category a call is counted whole in every group it has attempts in, so the groups do not add up to the total; attempt counts are those of the matching attempts only. */
        StatsMetrics: {
            calls: number;
            segments: components["schemas"]["StatsSegments"];
            /** @description Calls per outcome; an outcome nobody had is absent. */
            outcomes: components["schemas"]["StatsCounts"];
            /** @description Calls per reason code; calls without a code are not counted. */
            codes: components["schemas"]["StatsCounts"];
            attempts: number;
            failed_attempts: number;
            blocked_failures: number;
            /** @description Failed attempts of successful calls per failure category. */
            blocked_by_category: components["schemas"]["StatsCounts"];
            switches: number;
            switched_calls: number;
            queued_calls: number;
            waited_calls: number;
            /** @description Hours the calls ran inside the window, summed over the calls. */
            call_hours: number;
            sessions: number;
            usage: {
                [key: string]: components["schemas"]["StatsUsageValue"];
            };
            /** @description The sum of cost_micros over the calls, leaving out null. null when no call has one, that is without calls, when none is priced and when all are exempt; 0 when every call is no_usage. A lower bound when unpriced_calls is above 0, and without the calls counted in cost_missing_calls. In a group by account, adapter or category only the matching attempts count, so the account groups add up to the total; the cost of attempts that were not retained goes to the groups of their account and adapter and to no category group. */
            cost_micros: number | null;
            /** @description The same sum of list_cost_micros; a lower bound when list_unpriced_calls is above 0. */
            list_cost_micros: number | null;
            /** @description The same sum of failed_cost_micros, a part of cost_micros; a lower bound when unpriced_calls is above 0. */
            failed_cost_micros: number | null;
            /** @description The same sum of blocked_cost_micros, a part of failed_cost_micros; a lower bound when unpriced_calls is above 0. */
            blocked_cost_micros: number | null;
            /** @description Calls that pricing_status=unpriced finds; null when pricing is not enabled. In a group by account, adapter or category a call counts by its matching attempts only, so the filter together with the group finds every counted call and possibly more; elsewhere the numbers are equal. The same holds for the next two counts. */
            unpriced_calls: number | null;
            /** @description Calls that list_unpriced=true finds; null when pricing is not enabled. */
            list_unpriced_calls: number | null;
            /** @description Calls that cost_missing=true finds, with usage but without a usable cost record; no amount here includes them. null when pricing is not enabled. */
            cost_missing_calls: number | null;
            /** @description Absent stages did not wait. The key is absent from adapter and category groups, because a wait names no adapter and no failure category; the total and every other group carry it, {} when nothing waited. */
            waits?: components["schemas"]["StatsWaits"];
            /** @description True when some waits of the object were not kept, so median_ms and p95_ms rest on fewer samples than count. With while_full it is instead true in the cases the while_full parameter describes; count and the quantiles then cover the same samples. */
            waits_partial: boolean;
            /**
             * Format: date-time
             * @description The end of the latest call of the object; null without calls.
             */
            last_call_at: string | null;
        };
        /** @description Waits per stage; a stage nothing waited in is absent. */
        StatsWaits: {
            [key: string]: components["schemas"]["StatsWait"];
        };
        StatsTotal: components["schemas"]["StatsMetrics"] & {
            waits: components["schemas"]["StatsWaits"];
        };
        StatsGroup: components["schemas"]["StatsMetrics"] & {
            /** @description The value grouped by. null is the group of calls without a value, apart from the real string none; project and declared_project name the missing value none instead. A model is shown as the byte-wise smallest spelling in the group. */
            key: string | null;
            buckets: components["schemas"]["StatsBucket"][];
        };
        CallsStatsAnswer: {
            snapshot_at: components["schemas"]["SnapshotAt"];
            /** @description The ledger currency; every amount in micros counts millionths of it; null when pricing is not enabled. */
            currency: string | null;
            /** @description The currency to show amounts in; null when display conversion is off or pricing is not enabled. */
            display_currency: string | null;
            /** @description What one unit of currency is worth in display_currency at the instant of this answer, not at the time of the calls, so the same past cost can convert to another amount on another day while its micros never change. A plain decimal, rounded half away from zero to 12 significant digits, without an exponent or trailing zeros; null when display conversion is off or pricing is not enabled. */
            display_rate: string | null;
            /**
             * @description config for a hand-written rate, live for a rate fetched online, its cache included, and builtin for the rate shipped with the program. The live and builtin rates are converted from the euro reference rates of the European Central Bank. When neither currency is USD the rate is divided out of two rates, and the first of builtin, live and config among their sources is given; null when display conversion is off or pricing is not enabled.
             * @enum {unknown}
             */
            display_rate_source: "config" | "live" | "builtin" | null;
            /**
             * Format: date-time
             * @description UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank publication date, the earlier date of two rates; it is not an exact publication instant, and displays should extract the UTC date; null for config, and null when display conversion is off or pricing is not enabled.
             */
            display_rate_at: string | null;
            /** @description Whether the rate may be out of date. True for builtin and more than 24 hours after the last successful fetch, false for config, true when either of two rates is; null when display conversion is off or pricing is not enabled. */
            display_rate_stale: boolean | null;
            window: components["schemas"]["CallsWindow"];
            /** @description The width of a time bucket, chosen by the server from the length of the window. */
            bucket_ms: number;
            total: components["schemas"]["StatsTotal"];
            /** @description Only when dimension is given; null group first, then ascending by key. [] when nothing matched. */
            groups?: components["schemas"]["StatsGroup"][];
            /** @description Only buckets that hold calls, ascending by from. */
            buckets: components["schemas"]["StatsBucket"][];
        };
        /** @description The same five values as the row fields of the same name. blocked_failures is null for a call in flight. */
        CallStats: {
            failed_attempts: number;
            blocked_failures: number | null;
            switches: number;
            queued_ms: number;
            waited_ms: number;
        };
        CallAttemptRecord: {
            seq: number;
            round: number;
            continues: number;
            reasks: number;
            sub: boolean;
            sent: boolean;
            probe: boolean;
            account: string | null;
            adapter: string | null;
            model: string | null;
            upstream_model: string | null;
            /** @enum {unknown} */
            admission: "immediate" | "queued" | "rpm" | "none" | null;
            stop_reason: string | null;
            /** @enum {unknown} */
            category: "transient" | "source_dead" | "request_rejected" | "result_invalid" | null;
            /** @enum {unknown} */
            breaker: "opened" | "closed" | "probe_returned" | null;
            judge: string | null;
            status: number | null;
            /** Format: date-time */
            start: string | null;
            /** @enum {unknown} */
            end: "success" | "failure" | "stopped" | "internal_error" | "unsupported" | null;
            /** @enum {unknown} */
            next: "answered" | "sub_attempt" | "continued" | "next_candidate" | "new_round" | "ended" | null;
            marks: ("pushback" | "unreached" | "skip_adapter" | "empty_reply" | "refused")[];
            cooled: components["schemas"]["CallCooldown"] | null;
            usage: {
                [key: string]: components["schemas"]["UsageValue"];
            };
            /** @description The first that holds, from the top. null when the list_unpriced of the call is null; the cost when the attempt has a price; null when it is metered without one; 0 when it has no usage. */
            cost_micros: number | null;
            /** @description The cost at the list price, judged on its own by the same steps. */
            list_cost_micros: number | null;
            /**
             * @description Where the price came from. account_model is written for this account and model, account_default for every model of this account, model_default for this model on every account, catalog is the published price times the rate of the account, and highest_known is the highest price written for this model on another account. null when cost_micros is null and for an attempt without usage.
             * @enum {unknown}
             */
            price_source: "account_model" | "account_default" | "model_default" | "catalog" | "highest_known" | null;
            admission_wait_ms: number;
            first_event_ms: number | null;
            generation_ms: number;
            /** @description The redacted, truncated error text of the attempt as recorded; null for a call in flight. */
            error: string | null;
            /** @description The upstream request id of the attempt as recorded; null for a call in flight. */
            request_id: string | null;
        };
        /** @description duration_ms is null for the wait the call is in right now; its seq is 0. For an admission wait, account is the account that let the call through. While the call waits, or when no account let it through, account is the account waited on if the call waited on one account, and null if it waited on several accounts of the same model at once. */
        CallWaitRecord: {
            /** @enum {unknown} */
            stage: "admission" | "rpm" | "round" | "quota_restore" | "continuation" | "project";
            account: string | null;
            seq: number;
            /** Format: date-time */
            start: string | null;
            duration_ms: number | null;
        };
        CallSkipRecord: {
            round: number;
            account: string | null;
            model: string | null;
            /** @enum {unknown} */
            reason: "cooling" | "model_cooling" | "credential_locked" | "breaker_open" | "breaker_probing" | "adapter_skipped" | "adapter_missing" | "adapter_failed" | "translator_missing" | "queue_full" | "queue_wait" | "rpm" | "removed" | "unusable" | "breaker_gate" | null;
            cause: string | null;
            /** Format: date-time */
            until: string | null;
        };
        /** @description Lightweight digest of the attempts, skips and waits that were not retained as records. null for a finished call without omitted items, for a call recorded before digests existed, and for a call in flight without detail. */
        CallSummaries: {
            attempts: {
                buckets: {
                    account: string | null;
                    adapter: string | null;
                    model: string | null;
                    /** @enum {unknown} */
                    category: "transient" | "source_dead" | "request_rejected" | "result_invalid" | null;
                    /** @enum {unknown} */
                    admission: "immediate" | "queued" | "rpm" | "none" | null;
                    /** @enum {unknown} */
                    end: "success" | "failure" | "stopped" | "internal_error" | "unsupported" | null;
                    stop_reason: string | null;
                    marks: ("pushback" | "unreached" | "skip_adapter" | "empty_reply" | "refused")[];
                    status: number | null;
                    count: number;
                    first_seq: number;
                    last_seq: number;
                    /** Format: date-time */
                    first_at: string | null;
                    /** Format: date-time */
                    last_at: string | null;
                    truncated: boolean;
                }[];
                overflow: {
                    count: number;
                    failed: number;
                    /** Format: date-time */
                    first_at: string | null;
                    /** Format: date-time */
                    last_at: string | null;
                };
                triggers: {
                    seq: number;
                    account: string | null;
                    model: string | null;
                    /** Format: date-time */
                    start: string | null;
                    truncated: boolean;
                }[];
                trigger_overflow: number;
                slowest: {
                    seq: number;
                    account: string | null;
                    model: string | null;
                    /** Format: date-time */
                    start: string | null;
                    first_event_ns: number;
                    /** @enum {unknown} */
                    end: "success" | "failure" | "stopped" | "internal_error" | "unsupported" | null;
                    stop_reason: string | null;
                    truncated: boolean;
                }[];
                slowest_overflow: number;
                slowest_dropped_max_ns: number;
                watchdog: {
                    seq: number;
                    account: string | null;
                    model: string | null;
                    /** Format: date-time */
                    start: string | null;
                    first_event_ns: number;
                    /** @enum {unknown} */
                    end: "success" | "failure" | "stopped" | "internal_error" | "unsupported" | null;
                    stop_reason: string | null;
                    truncated: boolean;
                }[];
                watchdog_overflow: number;
            };
            skips: {
                buckets: {
                    round: number;
                    account: string | null;
                    /** @enum {unknown} */
                    reason: "cooling" | "model_cooling" | "credential_locked" | "breaker_open" | "breaker_probing" | "adapter_skipped" | "adapter_missing" | "adapter_failed" | "translator_missing" | "queue_full" | "queue_wait" | "rpm" | "removed" | "unusable" | "breaker_gate" | null;
                    cause: string | null;
                    count: number;
                    /** Format: date-time */
                    until_min: string | null;
                    /** Format: date-time */
                    until_max: string | null;
                    truncated: boolean;
                }[];
                overflow: {
                    count: number;
                    /** Format: date-time */
                    until_min: string | null;
                    /** Format: date-time */
                    until_max: string | null;
                };
            };
            waits: {
                buckets: {
                    /** @enum {unknown} */
                    stage: "admission" | "rpm" | "round" | "quota_restore" | "continuation" | "project";
                    account: string | null;
                    count: number;
                    total_ns: number;
                    max_ns: number;
                    /** Format: date-time */
                    first_at: string | null;
                    /** Format: date-time */
                    last_at: string | null;
                    truncated: boolean;
                }[];
                overflow: {
                    stages: {
                        /** @enum {unknown} */
                        stage: "admission" | "rpm" | "round" | "quota_restore" | "continuation" | "project";
                        count: number;
                        total_ns: number;
                        max_ns: number;
                    }[];
                };
            };
        };
        CallDetail: components["schemas"]["CallFields"] & {
            snapshot_at: components["schemas"]["SnapshotAt"];
            /** @description The ledger currency; every amount in micros counts millionths of it; null when pricing is not enabled. */
            currency: string | null;
            /** @description The currency to show amounts in; null when display conversion is off or pricing is not enabled. */
            display_currency: string | null;
            /** @description What one unit of currency is worth in display_currency at the instant of this answer, not at the time of the calls, so the same past cost can convert to another amount on another day while its micros never change. A plain decimal, rounded half away from zero to 12 significant digits, without an exponent or trailing zeros; null when display conversion is off or pricing is not enabled. */
            display_rate: string | null;
            /**
             * @description config for a hand-written rate, live for a rate fetched online, its cache included, and builtin for the rate shipped with the program. The live and builtin rates are converted from the euro reference rates of the European Central Bank. When neither currency is USD the rate is divided out of two rates, and the first of builtin, live and config among their sources is given; null when display conversion is off or pricing is not enabled.
             * @enum {unknown}
             */
            display_rate_source: "config" | "live" | "builtin" | null;
            /**
             * Format: date-time
             * @description UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank publication date, the earlier date of two rates; it is not an exact publication instant, and displays should extract the UTC date; null for config, and null when display conversion is off or pricing is not enabled.
             */
            display_rate_at: string | null;
            /** @description Whether the rate may be out of date. True for builtin and more than 24 hours after the last successful fetch, false for config, true when either of two rates is; null when display conversion is off or pricing is not enabled. */
            display_rate_stale: boolean | null;
            /** @description The price table in force when the call began; one call uses one table for all its attempts. null without a usable cost record and when pricing_status is no_usage or exempt. */
            price_version: string | null;
            /** @description The error text returned to the caller as recorded, redacted by the recorder; null for a call in flight or when empty. */
            message: string | null;
            upstream_error_body: boolean | null;
            /** @description The X-Godwit- response headers written for the call; {} when none, null in flight. */
            sent_headers: {
                [key: string]: string;
            } | null;
            /** Format: date-time */
            released_at: string | null;
            keepalives: number | null;
            retry_after_s: number | null;
            attempt_records: components["schemas"]["CallAttemptRecord"][] | null;
            waits: components["schemas"]["CallWaitRecord"][] | null;
            skips: components["schemas"]["CallSkipRecord"][] | null;
            omitted_attempts: number | null;
            omitted_waits: number | null;
            omitted_skips: number | null;
            /** @description Always true for a finished call; false for a call in flight without an observer plugin, when the three lists and three omitted counts are null. */
            detail_available: boolean;
            stats: components["schemas"]["CallStats"] | null;
            summaries: components["schemas"]["CallSummaries"] | null;
        };
        /** @description Which shared accounts are allowed: an account is allowed when all is true, when it has one of the source tags, or when its ID is listed. A member left out of a request is false or empty; an answer gives all three. */
        SourceAccess: {
            /** @description true for every shared account; source_tags and accounts are then empty. */
            all?: boolean;
            source_tags?: string[];
            /** @description Account IDs, compared byte for byte. */
            accounts?: string[];
        };
        /** @description Which models are allowed. A member left out of a request is false or empty; an answer gives both. */
        ModelAccess: {
            /** @description true for every model; models is then empty. */
            all?: boolean;
            /** @description Compared by model key, case-insensitively. */
            models?: string[];
        };
        TeamUser: {
            id: string;
            username: string;
            /** @enum {string} */
            role: "admin" | "member";
            /** @enum {string} */
            status: "active" | "disabled";
            must_change_password: boolean;
            /** @description Names of the groups of the user, in ascending order. */
            groups: string[];
            /** @description Names of the shared projects the user is a member of, in ascending order; the personal project is not listed. */
            projects: string[];
            /** @description Sources granted on top of the groups; null when not set. Only for members. */
            extra_sources: components["schemas"]["SourceAccess"] | null;
            /** @description Limit on the sources the groups and extra_sources grant; null when not set. */
            restrict_sources: components["schemas"]["SourceAccess"] | null;
            /** @description Models granted on top of the groups; null when not set. Only for members. */
            extra_models: components["schemas"]["ModelAccess"] | null;
            /** @description Limit on the models; null when not set. */
            restrict_models: components["schemas"]["ModelAccess"] | null;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        TeamUsers: {
            users: components["schemas"]["TeamUser"][];
        };
        CreateUserRequest: {
            username: string;
            /** @enum {string} */
            role: "admin" | "member";
            password: string;
        };
        ChangeUserRoleRequest: {
            id: string;
            /** @enum {string} */
            role: "admin" | "member";
        };
        UserPasswordRequest: {
            id: string;
            password: string;
        };
        UserIDRequest: {
            id: string;
        };
        UserAccessRequest: {
            id: string;
            extra_sources?: components["schemas"]["SourceAccess"] | null;
            restrict_sources?: components["schemas"]["SourceAccess"] | null;
            extra_models?: components["schemas"]["ModelAccess"] | null;
            restrict_models?: components["schemas"]["ModelAccess"] | null;
        };
        TeamGroup: {
            name: string;
            description: string;
            source_access: components["schemas"]["SourceAccess"];
            model_access: components["schemas"]["ModelAccess"];
            /** @description In ascending order of user ID. */
            members: {
                user_id: string;
                username: string;
            }[];
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
        };
        TeamGroups: {
            groups: components["schemas"]["TeamGroup"][];
        };
        CreateGroupRequest: {
            name: string;
            description?: string;
            source_access?: components["schemas"]["SourceAccess"];
            model_access?: components["schemas"]["ModelAccess"];
            /** @description User IDs. */
            members?: string[];
        };
        UpdateGroupRequest: {
            name: string;
            new_name?: string;
            description?: string;
            source_access?: components["schemas"]["SourceAccess"];
            model_access?: components["schemas"]["ModelAccess"];
            /** @description User IDs. */
            members?: string[];
        };
        NamedRequest: {
            name: string;
        };
        DeleteGroupResult: {
            name: string;
            /** @constant */
            result: "deleted";
        };
        TeamProject: {
            name: string;
            /**
             * @description config for a project of the configuration file, which is read-only here; store for a stored one.
             * @enum {string}
             */
            origin: "config" | "store";
            is_personal: boolean;
            /** @description null when not set. */
            policy: string | null;
            /** @description A duration in the Go duration notation, none for explicitly no deadline, null when not set. */
            deadline: string | null;
            /** @description The models the project may use; null for every model. */
            models: string[] | null;
            /** @description The accounts the project may use; null for every account. */
            accounts: string[] | null;
            max_concurrency: number | null;
            queue_limit: number | null;
            queue_wait_s: number | null;
            /** @description The users granted this shared project; empty for a personal project. */
            members: {
                user_id: string;
                username: string;
                /** Format: date-time */
                granted_at: string | null;
            }[];
            /**
             * Format: date-time
             * @description null for a project of the configuration file.
             */
            created_at: string | null;
            /**
             * Format: date-time
             * @description null for a project of the configuration file.
             */
            updated_at: string | null;
        };
        TeamProjects: {
            projects: components["schemas"]["TeamProject"][];
        };
        ProjectSettingsRequest: {
            name: string;
            /** @description null when not set. */
            policy?: string | null;
            /** @description A duration in the Go duration notation, none for explicitly no deadline, null when not set. */
            deadline?: string | null;
            /** @description The models the project may use; null for every model. */
            models?: string[] | null;
            /** @description The accounts the project may use; null for every account. */
            accounts?: string[] | null;
            max_concurrency?: number | null;
            queue_limit?: number | null;
            queue_wait_s?: number | null;
        };
        UpdateProjectRequest: {
            name: string;
            /** @description null when not set. */
            policy?: string | null;
            /** @description A duration in the Go duration notation, none for explicitly no deadline, null when not set. */
            deadline?: string | null;
            /** @description The models the project may use; null for every model. */
            models?: string[] | null;
            /** @description The accounts the project may use; null for every account. */
            accounts?: string[] | null;
            max_concurrency?: number | null;
            queue_limit?: number | null;
            queue_wait_s?: number | null;
        };
        DeleteProjectResult: {
            name: string;
            /** @constant */
            result: "deleted";
        };
        ProjectMemberRequest: {
            user_id: string;
            project: string;
        };
        GrantMemberResult: {
            user_id: string;
            project: string;
            /** @constant */
            result: "granted";
        };
        RevokeMemberResult: {
            user_id: string;
            project: string;
            /** @constant */
            result: "revoked";
        };
        TeamKey: {
            id: string;
            /** @description The first characters of the key. */
            prefix: string;
            name: string;
            owner_id: string;
            owner_username: string;
            /** @description The key this one was derived from; null for a top-level key. */
            parent_id: string | null;
            /** @constant */
            origin: "store";
            /** @description The one project every call of the key uses; not together with projects or no_project. null when not bound. */
            bound_project: string | null;
            /** @description The projects a call may name. */
            projects: string[];
            /**
             * @description What happens to a call that names no project: allow counts it without a project, reject refuses it, personal counts it in the personal project of the owner. null for a bound key; a new key without a value gets reject.
             * @enum {unknown}
             */
            no_project: "allow" | "reject" | "personal" | null;
            /** @description null when the key does not narrow the models of its owner. */
            model_access: components["schemas"]["ModelAccess"] | null;
            /** @description null when the key does not narrow the sources of its owner. */
            source_access: components["schemas"]["SourceAccess"] | null;
            /** @description IP addresses or CIDR ranges a caller may come from; empty for every address. They are matched against the direct TCP peer, which is the proxy when the gateway is behind a reverse proxy. */
            allowed_cidrs: string[];
            /** @enum {string} */
            status: "active" | "disabled" | "expired";
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            updated_at: string;
            /** Format: date-time */
            expires_at: string | null;
            /**
             * Format: date-time
             * @description When the key was disabled; null for an active key.
             */
            archived_at: string | null;
        };
        TeamKeys: {
            keys: components["schemas"]["TeamKey"][];
        };
        IssuedKey: {
            /** @description The plaintext key, given only in this answer. */
            key: string;
            item: components["schemas"]["TeamKey"];
        };
        CreateKeyRequest: {
            owner_id: string;
            name: string;
            /** @description The one project every call of the key uses; not together with projects or no_project. null when not bound. */
            bound_project?: string | null;
            projects?: string[] | null;
            /**
             * @description What happens to a call that names no project: allow counts it without a project, reject refuses it, personal counts it in the personal project of the owner. null for a bound key; a new key without a value gets reject.
             * @enum {unknown}
             */
            no_project?: "allow" | "reject" | "personal" | null;
            /** @description null when the key does not narrow the models of its owner. */
            model_access?: components["schemas"]["ModelAccess"] | null;
            /** @description null when the key does not narrow the sources of its owner. */
            source_access?: components["schemas"]["SourceAccess"] | null;
            /** @description IP addresses or CIDR ranges a caller may come from; empty for every address. They are matched against the direct TCP peer, which is the proxy when the gateway is behind a reverse proxy. */
            allowed_cidrs?: string[] | null;
            /**
             * Format: date-time
             * @description null for no expiry.
             */
            expires_at?: string | null;
        };
        DeriveKeyRequest: {
            parent_id: string;
            name: string;
            /** @description The one project every call of the key uses; not together with projects or no_project. null when not bound. */
            bound_project?: string | null;
            projects?: string[] | null;
            /**
             * @description What happens to a call that names no project: allow counts it without a project, reject refuses it, personal counts it in the personal project of the owner. null for a bound key; a new key without a value gets reject.
             * @enum {unknown}
             */
            no_project?: "allow" | "reject" | "personal" | null;
            /** @description null when the key does not narrow the models of its owner. */
            model_access?: components["schemas"]["ModelAccess"] | null;
            /** @description null when the key does not narrow the sources of its owner. */
            source_access?: components["schemas"]["SourceAccess"] | null;
            /** @description IP addresses or CIDR ranges a caller may come from; empty for every address. They are matched against the direct TCP peer, which is the proxy when the gateway is behind a reverse proxy. */
            allowed_cidrs?: string[] | null;
            /**
             * Format: date-time
             * @description null for no expiry.
             */
            expires_at?: string | null;
        };
        KeyIDRequest: {
            id: string;
        };
        KeyAccessRequest: {
            id: string;
            /** @description The one project every call of the key uses; not together with projects or no_project. null when not bound. */
            bound_project?: string | null;
            projects?: string[] | null;
            /**
             * @description What happens to a call that names no project: allow counts it without a project, reject refuses it, personal counts it in the personal project of the owner. null for a bound key; a new key without a value gets reject.
             * @enum {unknown}
             */
            no_project?: "allow" | "reject" | "personal" | null;
            /** @description null when the key does not narrow the models of its owner. */
            model_access?: components["schemas"]["ModelAccess"] | null;
            /** @description null when the key does not narrow the sources of its owner. */
            source_access?: components["schemas"]["SourceAccess"] | null;
            /** @description IP addresses or CIDR ranges a caller may come from; empty for every address. They are matched against the direct TCP peer, which is the proxy when the gateway is behind a reverse proxy. */
            allowed_cidrs?: string[] | null;
            /**
             * Format: date-time
             * @description null for no expiry.
             */
            expires_at?: string | null;
        };
        DisableKeyResult: {
            id: string;
            /** @constant */
            result: "disabled";
        };
        MyKey: {
            id: string;
            name: string;
            owner_id: string;
            parent_id: string | null;
            /** @constant */
            origin: "store";
            /** @description The one project every call of the key uses; not together with projects or no_project. null when not bound. */
            bound_project: string | null;
            /** @description The projects a call may name. */
            projects: string[];
            /**
             * @description What happens to a call that names no project: allow counts it without a project, reject refuses it, personal counts it in the personal project of the owner. null for a bound key; a new key without a value gets reject.
             * @enum {unknown}
             */
            no_project: "allow" | "reject" | "personal" | null;
            /** @description null when the key does not narrow the models of its owner. */
            model_access: components["schemas"]["ModelAccess"] | null;
            /** @description null when the key does not narrow the sources of its owner. */
            source_access: components["schemas"]["SourceAccess"] | null;
            /** @description true when model_access or source_access names something the current user may no longer use; those entries are left out. */
            has_revoked_entries: boolean;
            /** @description IP addresses or CIDR ranges a caller may come from; empty for every address. They are matched against the direct TCP peer, which is the proxy when the gateway is behind a reverse proxy. */
            allowed_cidrs: string[];
            /** @enum {string} */
            status: "active" | "disabled" | "expired";
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            expires_at: string | null;
            /** Format: date-time */
            archived_at: string | null;
        };
        MyKeysAnswer: {
            keys: components["schemas"]["MyKey"][];
        };
        IssuedMyKey: {
            /** @description The plaintext key, given only in this answer. */
            key: string;
            item: components["schemas"]["MyKey"];
        };
        CreateMyKeyRequest: {
            name: string;
            /** @description The one project every call of the key uses; not together with projects or no_project. null when not bound. */
            bound_project?: string | null;
            projects?: string[] | null;
            /**
             * @description What happens to a call that names no project: allow counts it without a project, reject refuses it, personal counts it in the personal project of the owner. null for a bound key; a new key without a value gets reject.
             * @enum {unknown}
             */
            no_project?: "allow" | "reject" | "personal" | null;
            /** @description null when the key does not narrow the models of its owner. */
            model_access?: components["schemas"]["ModelAccess"] | null;
            /** @description null when the key does not narrow the sources of its owner. */
            source_access?: components["schemas"]["SourceAccess"] | null;
            /** @description IP addresses or CIDR ranges a caller may come from; empty for every address. They are matched against the direct TCP peer, which is the proxy when the gateway is behind a reverse proxy. */
            allowed_cidrs?: string[] | null;
            /**
             * Format: date-time
             * @description null for no expiry.
             */
            expires_at?: string | null;
        };
        MySource: {
            id: string;
            preset: string | null;
            /** @description The tags of the account that grant it to the current user, in ascending order: all of them when every account is granted, none when the account is granted by its ID alone. */
            matched_source_tags: string[];
            /** @description The models of the account the current user may use, in ascending order. */
            models: string[];
            /**
             * @description The same word as state in accounts.
             * @enum {string}
             */
            state: "locked" | "balance_exhausted" | "quota_exhausted" | "breaker_open" | "half_open" | "cooling" | "low_balance" | "quota_tight" | "normal";
            /** @description Whether the account can serve at least one of models now. */
            scoped_callable: boolean;
            /** Format: date-time */
            cooldown_until: string | null;
            model_cooldowns: {
                model: string;
                /** Format: date-time */
                until: string;
            }[];
            /** @enum {string} */
            breaker_state: "closed" | "open" | "half_open";
            admission: {
                active: number;
                queued: number;
            };
        };
        MySourcesAnswer: {
            /**
             * Format: date-time
             * @description The instant of this read.
             */
            snapshot_at: string;
            summary: {
                total: number;
                scoped_callable: number;
            };
            sources: components["schemas"]["MySource"][];
        };
        MyUsageValue: {
            value: number;
            unit: string | null;
            /** @enum {unknown} */
            source: "measured" | "estimated" | "unavailable";
        };
        MyProject: {
            name: string;
            is_personal: boolean;
            /** @enum {string} */
            origin: "config" | "store";
            policy: string | null;
            deadline: string | null;
            max_concurrency: number | null;
            queue_limit: number | null;
            queue_wait_s: number | null;
            /** @description The models of the project the current user may use, in ascending order; null when neither limits them. */
            models: string[] | null;
            /** @description Counts of the calls the current user made in this project with own keys in the last seven days; null when the ledger is not enabled, not ready or failed. */
            own_summary: {
                /** Format: date-time */
                from: string;
                /** Format: date-time */
                to: string;
                calls: number;
                recovered: number;
                not_recovered: number;
                usage: {
                    [key: string]: components["schemas"]["MyUsageValue"];
                };
                /** @description The sum of list_cost_micros over these calls, leaving out null. null when no call has one; 0 when no call has metered usage. A lower bound when list_unpriced_calls is above 0, and without the calls counted in cost_missing_calls. */
                list_cost_micros: number | null;
                /** @description Calls that list_unpriced=true finds; null when pricing is not enabled. */
                list_unpriced_calls: number | null;
                /** @description Calls that cost_missing=true finds, with usage but without a usable cost record; null when pricing is not enabled. */
                cost_missing_calls: number | null;
                /** @description The ledger currency; every amount in micros counts millionths of it; null when pricing is not enabled. */
                currency: string | null;
                /** @description The currency to show amounts in; null when display conversion is off or pricing is not enabled. */
                display_currency: string | null;
                /** @description What one unit of currency is worth in display_currency at the instant of this answer, not at the time of the calls, so the same past cost can convert to another amount on another day while its micros never change. A plain decimal, rounded half away from zero to 12 significant digits, without an exponent or trailing zeros; null when display conversion is off or pricing is not enabled. */
                display_rate: string | null;
                /**
                 * @description config for a hand-written rate, live for a rate fetched online, its cache included, and builtin for the rate shipped with the program. The live and builtin rates are converted from the euro reference rates of the European Central Bank. When neither currency is USD the rate is divided out of two rates, and the first of builtin, live and config among their sources is given; null when display conversion is off or pricing is not enabled.
                 * @enum {unknown}
                 */
                display_rate_source: "config" | "live" | "builtin" | null;
                /**
                 * Format: date-time
                 * @description UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank publication date, the earlier date of two rates; it is not an exact publication instant, and displays should extract the UTC date; null for config, and null when display conversion is off or pricing is not enabled.
                 */
                display_rate_at: string | null;
                /** @description Whether the rate may be out of date. True for builtin and more than 24 hours after the last successful fetch, false for config, true when either of two rates is; null when display conversion is off or pricing is not enabled. */
                display_rate_stale: boolean | null;
            } | null;
        };
        MyProjectsAnswer: {
            projects: components["schemas"]["MyProject"][];
        };
        /** @description The window actually used, left-closed and right-open. from and to keep nanosecond precision and are not rounded; a window entirely before the coverage of the ledger has from later than to and clipped true. requested_from is null when no time parameter was given or period is all; without time parameters the seven-day default start still counts as the requested start for clipped. For segment=running both ends are the answer instant, period and requested_from are null and clipped is false. */
        MyCallsWindow: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            /** Format: date-time */
            requested_from: string | null;
            period: string | null;
            clipped: boolean;
        };
        MyCallLastFailure: {
            /** @description null also for an account the current user may no longer use. */
            account: string | null;
            model: string | null;
            status: number | null;
            /** @enum {unknown} */
            category: "transient" | "source_dead" | "request_rejected" | "result_invalid" | null;
            marks: ("pushback" | "unreached" | "skip_adapter" | "empty_reply" | "refused")[];
            /** Format: date-time */
            at: string | null;
        };
        /** @description reason is the closed cooldown reason vocabulary shared with accounts[].state_reason: the five reason words rate_limit, quota, source_dead, translation and model_unserved, any other recorded word is other. */
        MyCallCooldown: {
            /** @enum {unknown} */
            scope: "account" | "model" | "until_credential_change";
            model: string | null;
            /** @enum {unknown} */
            reason: "rate_limit" | "quota" | "source_dead" | "translation" | "model_unserved" | "other";
            /** Format: date-time */
            until: string | null;
        };
        /** @description The same five values as the row fields of the same name. blocked_failures is null for a call in flight. */
        MyCallStats: {
            failed_attempts: number;
            blocked_failures: number | null;
            switches: number;
            queued_ms: number;
            waited_ms: number;
        };
        MyCallFields: {
            id: string;
            /**
             * Format: date-time
             * @description The start instant of the process that made the call, nine fractional digits; id@process_start addresses the same record in calls/{id}.
             */
            process_start: string;
            /** Format: date-time */
            started_at: string;
            /**
             * Format: date-time
             * @description null for a call in flight.
             */
            ended_at: string | null;
            project: string | null;
            declared_project: string | null;
            key_id: string | null;
            session: string | null;
            call_kind: string | null;
            protocol: string | null;
            ingress: string | null;
            stream: boolean;
            cache_hit: boolean;
            direct_key: boolean;
            /** @description The requested model as written by the caller. */
            model: string | null;
            served_model: string | null;
            policy: string | null;
            /** @enum {unknown} */
            policy_source: "header" | "model" | "standard" | "project" | null;
            deadline_s: number | null;
            /** @enum {unknown} */
            deadline_source: "header" | "policy" | "kind" | "project" | null;
            /** @enum {unknown} */
            outcome: "success" | "request_rejected" | "refused" | "result_invalid" | "exhausted" | "deadline_exceeded" | "stalled" | "internal_error" | "canceled" | null;
            /** @enum {unknown} */
            reason: "retry_exhausted" | "no_sources" | null;
            code: string | null;
            /** @enum {unknown} */
            stop: "answered" | "cache_hit" | "refused" | "final_failure" | "failure_limit" | "retry_budget" | "round_limit" | "admission_full" | "adapter_full" | "wait_too_long" | "no_candidates" | "unsupported" | "deadline" | "stalled" | "caller_gone" | "internal_error" | null;
            status: number | null;
            /**
             * @description first_try, recovered, not_recovered, other or undetermined for a finished call; null for a call in flight.
             * @enum {unknown}
             */
            segment: "first_try" | "recovered" | "not_recovered" | "other" | "undetermined" | null;
            attempts: number;
            failed_attempts: number;
            /** @description Failed attempts of a successful call that the gateway absorbed; 0 for other finished outcomes, null in flight. */
            blocked_failures: number | null;
            switches: number;
            queued_ms: number;
            waited_ms: number;
            duration_ms: number;
            usage: {
                [key: string]: components["schemas"]["MyUsageValue"];
            };
            /** @description What the usage of the call would cost at list prices, in millionths of currency, an estimate and not a bill. The list price depends on the upstream model alone. 0 without metered usage; null when metered attempts exist and none of them has a list price; otherwise the sum of the known costs, a lower bound when list_unpriced is true. Also null for a call in flight, a cache hit, a direct key, a call with usage but without a usable cost record, and while pricing is not enabled. Never above 9007199254740991. */
            list_cost_micros: number | null;
            /** @description Whether a metered attempt has no list price; list_cost_micros is then null or a lower bound. null for a call in flight, a cache hit, a direct key, a call with usage but without a usable cost record, and while pricing is not enabled. */
            list_unpriced: boolean | null;
            /** @description null also for an account the current user may no longer use. */
            account: string | null;
            /**
             * @description Only for calls in flight.
             * @enum {unknown}
             */
            phase: "queued" | "waiting" | "attempting" | null;
            /** @enum {unknown} */
            stage: "admission" | "rpm" | "round" | "quota_restore" | "continuation" | "project" | null;
            phase_ms: number | null;
            /** Format: date-time */
            next_attempt_at: string | null;
            last_failure: components["schemas"]["MyCallLastFailure"] | null;
        };
        MyCallRow: components["schemas"]["MyCallFields"];
        MyCallsAnswer: {
            /**
             * Format: date-time
             * @description The instant of this read.
             */
            snapshot_at: string;
            /** @description The ledger currency; every amount in micros counts millionths of it; null when pricing is not enabled. */
            currency: string | null;
            /** @description The currency to show amounts in; null when display conversion is off or pricing is not enabled. */
            display_currency: string | null;
            /** @description What one unit of currency is worth in display_currency at the instant of this answer, not at the time of the calls, so the same past cost can convert to another amount on another day while its micros never change. A plain decimal, rounded half away from zero to 12 significant digits, without an exponent or trailing zeros; null when display conversion is off or pricing is not enabled. */
            display_rate: string | null;
            /**
             * @description config for a hand-written rate, live for a rate fetched online, its cache included, and builtin for the rate shipped with the program. The live and builtin rates are converted from the euro reference rates of the European Central Bank. When neither currency is USD the rate is divided out of two rates, and the first of builtin, live and config among their sources is given; null when display conversion is off or pricing is not enabled.
             * @enum {unknown}
             */
            display_rate_source: "config" | "live" | "builtin" | null;
            /**
             * Format: date-time
             * @description UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank publication date, the earlier date of two rates; it is not an exact publication instant, and displays should extract the UTC date; null for config, and null when display conversion is off or pricing is not enabled.
             */
            display_rate_at: string | null;
            /** @description Whether the rate may be out of date. True for builtin and more than 24 hours after the last successful fetch, false for config, true when either of two rates is; null when display conversion is off or pricing is not enabled. */
            display_rate_stale: boolean | null;
            window: components["schemas"]["MyCallsWindow"];
            total: number;
            offset: number;
            limit: number;
            rows: components["schemas"]["MyCallRow"][];
        };
        MyCallAttempt: {
            seq: number;
            round: number;
            continues: number;
            reasks: number;
            sub: boolean;
            sent: boolean;
            probe: boolean;
            /** @description null also for an account the current user may no longer use. */
            account: string | null;
            model: string | null;
            upstream_model: string | null;
            /** @enum {unknown} */
            admission: "immediate" | "queued" | "rpm" | "none" | null;
            stop_reason: string | null;
            /** @enum {unknown} */
            category: "transient" | "source_dead" | "request_rejected" | "result_invalid" | null;
            /** @enum {unknown} */
            breaker: "opened" | "closed" | "probe_returned" | null;
            judge: string | null;
            status: number | null;
            /** Format: date-time */
            start: string | null;
            /** @enum {unknown} */
            end: "success" | "failure" | "stopped" | "internal_error" | "unsupported" | null;
            /** @enum {unknown} */
            next: "answered" | "sub_attempt" | "continued" | "next_candidate" | "new_round" | "ended" | null;
            marks: ("pushback" | "unreached" | "skip_adapter" | "empty_reply" | "refused")[];
            cooled: components["schemas"]["MyCallCooldown"] | null;
            usage: {
                [key: string]: components["schemas"]["MyUsageValue"];
            };
            /** @description The first that holds, from the top. null when the list_unpriced of the call is null; the cost when the attempt has a list price; null when it is metered without one; 0 when it has no usage. */
            list_cost_micros: number | null;
            admission_wait_ms: number;
            first_event_ms: number | null;
            generation_ms: number;
        };
        /** @description duration_ms is null for the wait the call is in right now; its seq is 0. For an admission wait, account is the account that let the call through. While the call waits, or when no account let it through, account is the account waited on if the call waited on one account, and null if it waited on several accounts of the same model at once. An account the current user may no longer use is null. */
        MyCallWait: {
            /** @enum {unknown} */
            stage: "admission" | "rpm" | "round" | "quota_restore" | "continuation" | "project";
            account: string | null;
            seq: number;
            /** Format: date-time */
            start: string | null;
            duration_ms: number | null;
        };
        MyCallDetail: components["schemas"]["MyCallFields"] & {
            /**
             * Format: date-time
             * @description The instant of this read.
             */
            snapshot_at: string;
            /** @description The ledger currency; every amount in micros counts millionths of it; null when pricing is not enabled. */
            currency: string | null;
            /** @description The currency to show amounts in; null when display conversion is off or pricing is not enabled. */
            display_currency: string | null;
            /** @description What one unit of currency is worth in display_currency at the instant of this answer, not at the time of the calls, so the same past cost can convert to another amount on another day while its micros never change. A plain decimal, rounded half away from zero to 12 significant digits, without an exponent or trailing zeros; null when display conversion is off or pricing is not enabled. */
            display_rate: string | null;
            /**
             * @description config for a hand-written rate, live for a rate fetched online, its cache included, and builtin for the rate shipped with the program. The live and builtin rates are converted from the euro reference rates of the European Central Bank. When neither currency is USD the rate is divided out of two rates, and the first of builtin, live and config among their sources is given; null when display conversion is off or pricing is not enabled.
             * @enum {unknown}
             */
            display_rate_source: "config" | "live" | "builtin" | null;
            /**
             * Format: date-time
             * @description UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank publication date, the earlier date of two rates; it is not an exact publication instant, and displays should extract the UTC date; null for config, and null when display conversion is off or pricing is not enabled.
             */
            display_rate_at: string | null;
            /** @description Whether the rate may be out of date. True for builtin and more than 24 hours after the last successful fetch, false for config, true when either of two rates is; null when display conversion is off or pricing is not enabled. */
            display_rate_stale: boolean | null;
            /** @description The listed response headers that were written for the call; {} when none, null in flight. X-Godwit-Account is left out for an account the current user may no longer use. */
            sent_headers: {
                [key: string]: string;
            } | null;
            /** Format: date-time */
            released_at: string | null;
            keepalives: number | null;
            retry_after_s: number | null;
            attempt_records: components["schemas"]["MyCallAttempt"][] | null;
            waits: components["schemas"]["MyCallWait"][] | null;
            omitted_attempts: number | null;
            omitted_waits: number | null;
            /** @description Always true for a finished call; false for a call in flight without an observer plugin, when both lists and both omitted counts are null. */
            detail_available: boolean;
            stats: components["schemas"]["MyCallStats"] | null;
        };
        /** @description The five result segments; their sum is the number of calls of the object that carries them. */
        MyStatsSegments: {
            first_try: number;
            recovered: number;
            not_recovered: number;
            other: number;
            undetermined: number;
        };
        MyStatsCounts: {
            [key: string]: number;
        };
        /** @description value is the sum over the calls of the group. unit is the unit that the call kind of each call contributing to this measure declares for the measure name, as the call list does; null when a contributing call kind no longer declares it or the contributing call kinds disagree. source is estimated if any addend is estimated, otherwise measured if any is measured, otherwise unavailable. */
        MyStatsUsageValue: {
            value: number;
            unit: string | null;
            /** @enum {unknown} */
            source: "measured" | "estimated" | "unavailable";
        };
        /** @description count, total_ms and max_ms cover every wait of the stage, kept or summarised. median_ms and p95_ms come from the kept waits only and are null when none of them was kept. */
        MyStatsWait: {
            count: number;
            total_ms: number;
            median_ms: number | null;
            p95_ms: number | null;
            max_ms: number;
        };
        /** @description The calls that ended in [from, to); to is from plus bucket_ms. The first and last bucket may reach beyond the window. */
        MyStatsBucket: {
            /** Format: date-time */
            from: string;
            /** Format: date-time */
            to: string;
            calls: number;
            segments: components["schemas"]["MyStatsSegments"];
            /** @description The sum over the calls of the bucket, as in the object that carries the bucket. A bucket has no counts; the counts of that object tell whether its sums are complete. */
            list_cost_micros: number | null;
        };
        /** @description In a group by category a call is counted whole in every group it has attempts in, so the groups do not add up to the total; attempt counts are those of the matching attempts only. */
        MyStatsMetrics: {
            calls: number;
            segments: components["schemas"]["MyStatsSegments"];
            /** @description Calls per outcome; an outcome nobody had is absent. */
            outcomes: components["schemas"]["MyStatsCounts"];
            /** @description Calls per reason code; calls without a code are not counted. */
            codes: components["schemas"]["MyStatsCounts"];
            attempts: number;
            failed_attempts: number;
            blocked_failures: number;
            /** @description Failed attempts of successful calls per failure category. */
            blocked_by_category: components["schemas"]["MyStatsCounts"];
            switches: number;
            switched_calls: number;
            queued_calls: number;
            waited_calls: number;
            /** @description Hours the calls ran inside the window, summed over the calls. */
            call_hours: number;
            sessions: number;
            usage: {
                [key: string]: components["schemas"]["MyStatsUsageValue"];
            };
            /** @description The sum of list_cost_micros over the calls, leaving out null. null when no call has one; 0 when no call has metered usage. A lower bound when list_unpriced_calls is above 0, and without the calls counted in cost_missing_calls. In a group by category only the matching attempts count, and attempts that were not retained belong to no category group. */
            list_cost_micros: number | null;
            /** @description Calls that list_unpriced=true finds; null when pricing is not enabled. In a group by category a call counts by its matching attempts only, so the filter together with the group may find more. The same holds for cost_missing_calls. */
            list_unpriced_calls: number | null;
            /** @description Calls that cost_missing=true finds, with usage but without a usable cost record; list_cost_micros does not include them. null when pricing is not enabled. */
            cost_missing_calls: number | null;
            /** @description Absent stages did not wait. The key is absent from category groups, because a wait names no failure category. */
            waits?: components["schemas"]["MyStatsWaits"];
            /** @description True when some waits of the object were not kept, so median_ms and p95_ms rest on fewer samples than count. With while_full it is instead true in the cases the while_full parameter describes; count and the quantiles then cover the same samples. */
            waits_partial: boolean;
            /**
             * Format: date-time
             * @description The end of the latest call of the object; null without calls.
             */
            last_call_at: string | null;
        };
        /** @description Waits per stage; a stage nothing waited in is absent. */
        MyStatsWaits: {
            [key: string]: components["schemas"]["MyStatsWait"];
        };
        MyStatsTotal: components["schemas"]["MyStatsMetrics"] & {
            waits: components["schemas"]["MyStatsWaits"];
        };
        MyStatsGroup: components["schemas"]["MyStatsMetrics"] & {
            /** @description The value grouped by. null is the group of calls without a value, apart from the real string none; project and declared_project name the missing value none instead. A model is shown as the byte-wise smallest spelling in the group. */
            key: string | null;
            buckets: components["schemas"]["MyStatsBucket"][];
        };
        MyCallsStatsAnswer: {
            /**
             * Format: date-time
             * @description The instant of this read.
             */
            snapshot_at: string;
            /** @description The ledger currency; every amount in micros counts millionths of it; null when pricing is not enabled. */
            currency: string | null;
            /** @description The currency to show amounts in; null when display conversion is off or pricing is not enabled. */
            display_currency: string | null;
            /** @description What one unit of currency is worth in display_currency at the instant of this answer, not at the time of the calls, so the same past cost can convert to another amount on another day while its micros never change. A plain decimal, rounded half away from zero to 12 significant digits, without an exponent or trailing zeros; null when display conversion is off or pricing is not enabled. */
            display_rate: string | null;
            /**
             * @description config for a hand-written rate, live for a rate fetched online, its cache included, and builtin for the rate shipped with the program. The live and builtin rates are converted from the euro reference rates of the European Central Bank. When neither currency is USD the rate is divided out of two rates, and the first of builtin, live and config among their sources is given; null when display conversion is off or pricing is not enabled.
             * @enum {unknown}
             */
            display_rate_source: "config" | "live" | "builtin" | null;
            /**
             * Format: date-time
             * @description UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank publication date, the earlier date of two rates; it is not an exact publication instant, and displays should extract the UTC date; null for config, and null when display conversion is off or pricing is not enabled.
             */
            display_rate_at: string | null;
            /** @description Whether the rate may be out of date. True for builtin and more than 24 hours after the last successful fetch, false for config, true when either of two rates is; null when display conversion is off or pricing is not enabled. */
            display_rate_stale: boolean | null;
            window: components["schemas"]["MyCallsWindow"];
            /** @description The width of a time bucket, chosen by the server from the length of the window. */
            bucket_ms: number;
            total: components["schemas"]["MyStatsTotal"];
            /** @description Only when dimension is given; null group first, then ascending by key. [] when nothing matched. */
            groups?: components["schemas"]["MyStatsGroup"][];
            /** @description Only buckets that hold calls, ascending by from. */
            buckets: components["schemas"]["MyStatsBucket"][];
        };
        BudgetsAnswer: {
            snapshot_at: components["schemas"]["SnapshotAt"];
            /** @description The ledger currency; every amount in micros counts millionths of it; null when pricing is not enabled. */
            currency: string | null;
            /** @description The currency to show amounts in; null when display conversion is off or pricing is not enabled. */
            display_currency: string | null;
            /** @description What one unit of currency is worth in display_currency at the instant of this answer, not at the time of the calls, so the same past cost can convert to another amount on another day while its micros never change. A plain decimal, rounded half away from zero to 12 significant digits, without an exponent or trailing zeros; null when display conversion is off or pricing is not enabled. */
            display_rate: string | null;
            /**
             * @description config for a hand-written rate, live for a rate fetched online, its cache included, and builtin for the rate shipped with the program. The live and builtin rates are converted from the euro reference rates of the European Central Bank. When neither currency is USD the rate is divided out of two rates, and the first of builtin, live and config among their sources is given; null when display conversion is off or pricing is not enabled.
             * @enum {unknown}
             */
            display_rate_source: "config" | "live" | "builtin" | null;
            /**
             * Format: date-time
             * @description UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank publication date, the earlier date of two rates; it is not an exact publication instant, and displays should extract the UTC date; null for config, and null when display conversion is off or pricing is not enabled.
             */
            display_rate_at: string | null;
            /** @description Whether the rate may be out of date. True for builtin and more than 24 hours after the last successful fetch, false for config, true when either of two rates is; null when display conversion is off or pricing is not enabled. */
            display_rate_stale: boolean | null;
            /** @description The IANA name of the time zone that gives the borders of days, weeks and months; Local when the zone of the server applies. */
            timezone: string;
            /**
             * @description What happens to a call to a model without a list price when an enforced budget in list_cost covers it: deny refuses it, allow lets it through and counts 0.
             * @enum {unknown}
             */
            unpriced: "deny" | "allow";
            token_weights: components["schemas"]["TokenWeights"];
            count_log: components["schemas"]["BudgetCountLog"];
            /** @description Models that a budget in list_cost covers, whatever its scope and mode, and that at least one account serves with an upstream model without a list price. Budgets with target_missing true do not count. A listed model is refused only when none of its upstream models has a list price. Ordered as matched_models; [] when there are none and when pricing is not enabled. */
            unpriced_models: components["schemas"]["UnpricedModel"][];
            /** @description Every budget, those from the configuration file first, then by scope in the order of everybody, project, user, user in a project and key, then ascending by id. */
            rules: components["schemas"]["Budget"][];
        };
        /** @description A budget and its count. A call is let through only when every budget with enforce true that covers it has room. */
        Budget: {
            /** @description The id written in the configuration file, or bud_ and random characters for a stored budget. It also names the budget in the message of a refused call. */
            id: string;
            /**
             * @description config for a budget from the configuration file, which only an edit of that file changes, store for one created through this API.
             * @enum {unknown}
             */
            origin: "config" | "store";
            /**
             * @description Who the budget belongs to, given by the route that created it and never changed later; admin for a budget from the configuration file.
             * @enum {unknown}
             */
            managed_by: "admin" | "member";
            /** @description The project the calls must name; null when the budget is not limited to a project. */
            project: string | null;
            /** @description The owner of the keys the calls must use; null when the budget is not limited to a user. */
            user_id: string | null;
            /** @description The name of that user; null when user_id is null. */
            username: string | null;
            /** @description The key the calls must use, its child keys included; null when the budget is not limited to a key. */
            key_id: string | null;
            /** @description Which model names the budget covers, compared in any letter case with the whole name the caller uses: null for every model, a plain name for that model, a name with * where each * stands for any characters, or re: and an RE2 expression. A name that is only an alias of a covered model is not covered. uncovered_aliases shows such names. */
            model_pattern: string | null;
            /** @description At most 20 of the model names in service now that the budget covers, one spelling per model, ordered by name without regard to letter case. [] when it covers none now; null when model_pattern is null. Names that only template accounts serve are left out. */
            matched_models: string[] | null;
            /** @description How many models matched_models has without its limit of 20; null when it is null. */
            matched_model_count: number | null;
            /** @description At most 20 model names in service now that the budget does not cover although an account serves them with an upstream model whose name fits model_pattern; calls to them do not count here. Ordered as matched_models; null when model_pattern is null. */
            uncovered_aliases: string[] | null;
            /**
             * @description What is counted. list_cost adds up the list_cost_micros of the attempts, the same amount as in GET /admin/v1/calls, and never what an account was charged. tokens adds up standard tokens, see token_weights, and not the plain token totals of calls. requests counts calls that succeeded or used tokens. A cache hit counts as one call without tokens and cost. Calls with an upstream key of the caller do not count in list_cost.
             * @enum {unknown}
             */
            metric: "list_cost" | "tokens" | "requests";
            /** @description The most the budget allows in one cycle, in the unit given by metric: micros of cap_currency for list_cost, standard tokens for tokens and calls for requests. 0 refuses every call. */
            cap: number;
            /** @description The currency of cap, used, reserved and estimated when metric is list_cost, fixed when the budget was made; null for the other metrics. When it differs from currency the display rate does not apply to this budget. */
            cap_currency: string | null;
            /**
             * @description How long one count lasts. hours are periods of cycle_hours since 1970-01-01T00:00:00Z; day, week from Monday and month follow timezone; total never starts again. Tokens and cost count in the cycle in which the attempt ends, a call in the cycle in which it ends.
             * @enum {unknown}
             */
            cycle: "hours" | "day" | "week" | "month" | "total";
            /** @description The length of a period when cycle is hours; null otherwise. */
            cycle_hours: number | null;
            /** @description false counts as usual without refusing calls. */
            enforce: boolean;
            /** @description At most 200 bytes, empty when there is none. */
            note: string;
            /** @description Whether the project, user or key was deleted or is disabled, so that the budget covers no calls. */
            target_missing: boolean;
            /**
             * Format: date-time
             * @description When the budget was created; null for a budget from the configuration file.
             */
            created_at: string | null;
            /**
             * Format: date-time
             * @description When the budget was last changed; null for a budget from the configuration file.
             */
            updated_at: string | null;
            /**
             * Format: date-time
             * @description The start of the current cycle.
             */
            cycle_start: string;
            /**
             * Format: date-time
             * @description The end of the current cycle, when the count starts again; null when cycle is total.
             */
            cycle_end: string | null;
            /**
             * Format: date-time
             * @description The instant the count began: cycle_start, or the latest reset when that is later.
             */
            counted_since: string;
            /** @description What was counted since counted_since, in the unit of cap, estimated included. For list_cost it may differ from list_cost_micros in GET /admin/v1/calls/stats, which selects calls by their start and holds no estimates. */
            used: number;
            /** @description What calls in progress are expected to use, in the unit of cap; it goes away when they end. */
            reserved: number;
            /** @description The part of used that is an estimate, because calls succeeded without reporting usage. */
            estimated: number;
            /** @description Attempts counted as 0 because they had no list cost in cap_currency; always 0 unless metric is list_cost. */
            unpriced_attempts: number;
            /** @description Calls let through since counted_since that the budget would have refused if enforce were true. */
            would_reject_calls: number;
            /** @description Whether used and reserved together have reached cap, as judged by the server; new calls are then refused when enforce is true. */
            cap_reached: boolean;
            /** @description Whether earlier usage is still being read from the count log, so that used is still too low. */
            backfilling: boolean;
            /**
             * @description Why a budget in list_cost cannot count cost now: pricing is not enabled, or currency is no longer cap_currency. Calls it covers are then refused as unpriced says when enforce is true. null when it counts.
             * @enum {unknown}
             */
            problem: "pricing_unavailable" | "currency_changed" | null;
        };
        UnpricedModel: {
            /** @description The model name callers use. */
            model: string;
            /** @description Only the names without a list price, ascending; a price in the configuration file is written under this name. */
            upstream_models: string[];
        };
        /** @description The state of the count log, from which counts are restored after a start. */
        BudgetCountLog: {
            /**
             * @description memory keeps no count log; every count starts at zero when the program starts.
             * @enum {string}
             */
            storage: "file" | "memory";
            /** @description Failed writes and lines given up because the queue was full. */
            write_errors: number;
            /**
             * Format: date-time
             * @description The latest failed write; null without one.
             */
            last_error_at: string | null;
            /**
             * Format: date-time
             * @description When the writes began to fail; null while they succeed.
             */
            failing_since: string | null;
        };
        /** @description What one token of each kind is worth in standard tokens, as plain decimals without an exponent or trailing zeros. The quantities of an attempt are rounded to whole tokens, multiplied by their weights and added up, and the sum is rounded once, half away from zero. New weights apply to attempts that end after they came into force; earlier counts stay. */
        TokenWeights: {
            /** @description The weight of input_tokens. */
            input: string;
            /** @description The weight of output_tokens. */
            output: string;
            /** @description The weight of cache_read_tokens. */
            cache_read: string;
            /** @description The weight of cache_write_tokens without the part in cache_write_1h_tokens. */
            cache_write: string;
            /** @description The weight of cache_write_1h_tokens, of which at most cache_write_tokens count. */
            cache_write_1h: string;
        };
        CreateBudgetRequest: {
            /** @description A project of the configuration file, a stored project or a personal project ~username; not together with key_id. */
            project?: string | null;
            /** @description Not together with key_id. */
            user_id?: string | null;
            /** @description A key of the configuration file or a stored key; not together with project or user_id. */
            key_id?: string | null;
            /** @description Which model names the budget covers, compared in any letter case with the whole name the caller uses: null for every model, a plain name for that model, a name with * where each * stands for any characters, or re: and an RE2 expression. A name that is only an alias of a covered model is not covered. Spaces around it are dropped, and only spaces are refused. An expression must compile by itself, and compiled for the whole name it may have at most 1000 instructions. Whether a model of that name exists is not checked. */
            model_pattern?: string | null;
            /**
             * @description As in the answer; list_cost needs pricing to be enabled and is counted in the ledger currency of this moment.
             * @enum {unknown}
             */
            metric: "list_cost" | "tokens" | "requests";
            /** @description In the unit given by metric: micros of the ledger currency for list_cost, standard tokens for tokens and calls for requests. 0 refuses every call. */
            cap: number;
            /**
             * @description As in the answer.
             * @enum {unknown}
             */
            cycle: "hours" | "day" | "week" | "month" | "total";
            /** @description Needed when cycle is hours; absent or null otherwise. */
            cycle_hours?: number | null;
            /**
             * @description false counts without refusing calls.
             * @default true
             */
            enforce: boolean;
            /**
             * @description At most 200 bytes.
             * @default
             */
            note: string;
        };
        UpdateBudgetRequest: {
            id: string;
            /** @description In the unit given by metric: micros of cap_currency, standard tokens or calls. A cap below used refuses new calls at once. */
            cap?: number;
            /** @description false counts without refusing calls. */
            enforce?: boolean;
            /** @description At most 200 bytes. */
            note?: string;
        };
        BudgetIDRequest: {
            id: string;
        };
        DeleteBudgetResult: {
            id: string;
            /** @constant */
            result: "deleted";
        };
        MyBudgetsAnswer: {
            snapshot_at: components["schemas"]["SnapshotAt"];
            /** @description The ledger currency; every amount in micros counts millionths of it; null when pricing is not enabled. */
            currency: string | null;
            /** @description The currency to show amounts in; null when display conversion is off or pricing is not enabled. */
            display_currency: string | null;
            /** @description What one unit of currency is worth in display_currency at the instant of this answer, not at the time of the calls, so the same past cost can convert to another amount on another day while its micros never change. A plain decimal, rounded half away from zero to 12 significant digits, without an exponent or trailing zeros; null when display conversion is off or pricing is not enabled. */
            display_rate: string | null;
            /**
             * @description config for a hand-written rate, live for a rate fetched online, its cache included, and builtin for the rate shipped with the program. The live and builtin rates are converted from the euro reference rates of the European Central Bank. When neither currency is USD the rate is divided out of two rates, and the first of builtin, live and config among their sources is given; null when display conversion is off or pricing is not enabled.
             * @enum {unknown}
             */
            display_rate_source: "config" | "live" | "builtin" | null;
            /**
             * Format: date-time
             * @description UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank publication date, the earlier date of two rates; it is not an exact publication instant, and displays should extract the UTC date; null for config, and null when display conversion is off or pricing is not enabled.
             */
            display_rate_at: string | null;
            /** @description Whether the rate may be out of date. True for builtin and more than 24 hours after the last successful fetch, false for config, true when either of two rates is; null when display conversion is off or pricing is not enabled. */
            display_rate_stale: boolean | null;
            /** @description The IANA name of the time zone that gives the borders of days, weeks and months; Local when the zone of the server applies. */
            timezone: string;
            /**
             * @description What happens to a call to a model without a list price when an enforced budget in list_cost covers it: deny refuses it, allow lets it through and counts 0.
             * @enum {unknown}
             */
            unpriced: "deny" | "allow";
            token_weights: components["schemas"]["TokenWeights"];
            /** @description Budgets on the current user, also those limited to a project as well, and on the keys of the current user, disabled keys included. Ordered as the rules of GET /admin/v1/budgets. */
            own: components["schemas"]["MyOwnBudget"][];
            /** @description Budgets on every call of the gateway or on every call of a project the current user may use. Ordered as own. */
            shared: components["schemas"]["MySharedBudget"][];
        };
        /** @description A budget on the current user or on one of their keys, and its count. */
        MyOwnBudget: {
            /** @description The id written in the configuration file, or bud_ and random characters for a stored budget. It also names the budget in the message of a refused call. */
            id: string;
            /**
             * @description config for a budget from the configuration file, which only an edit of that file changes, store for one created through this API.
             * @enum {unknown}
             */
            origin: "config" | "store";
            /**
             * @description Who the budget belongs to, given by the route that created it and never changed later; admin for a budget from the configuration file.
             * @enum {unknown}
             */
            managed_by: "admin" | "member";
            /** @description Whether the current user may change, reset and delete the budget; true exactly when managed_by is member. */
            editable: boolean;
            /** @description The project the calls must name; null when the budget is not limited to a project. */
            project: string | null;
            /** @description The key the calls must use, its child keys included; null when the budget is not limited to a key. */
            key_id: string | null;
            /** @description Which model names the budget covers, compared in any letter case with the whole name the caller uses: null for every model, a plain name for that model, a name with * where each * stands for any characters, or re: and an RE2 expression. A name that is only an alias of a covered model is not covered. Also null for an re: expression an administrator wrote; matched_models then still tells the models. */
            model_pattern: string | null;
            /** @description At most 20 of the model names in service now that the budget covers, one spelling per model, ordered by name without regard to letter case. Only models the current user may use. [] when it covers none of them; null when it covers every model. */
            matched_models: string[] | null;
            /** @description How many models matched_models has without its limit of 20; null when it is null. */
            matched_model_count: number | null;
            /**
             * @description What is counted. list_cost adds up the list_cost_micros of the attempts, the same amount as in GET /admin/v1/my/calls, and never what an account was charged. tokens adds up standard tokens, see token_weights, and not the plain token totals of calls. requests counts calls that succeeded or used tokens. A cache hit counts as one call without tokens and cost. Calls with an upstream key of the caller do not count in list_cost.
             * @enum {unknown}
             */
            metric: "list_cost" | "tokens" | "requests";
            /** @description The most the budget allows in one cycle, in the unit given by metric: micros of cap_currency for list_cost, standard tokens for tokens and calls for requests. 0 refuses every call. */
            cap: number;
            /** @description The currency of cap, used, reserved and estimated when metric is list_cost, fixed when the budget was made; null for the other metrics. When it differs from currency the display rate does not apply to this budget. */
            cap_currency: string | null;
            /**
             * @description How long one count lasts. hours are periods of cycle_hours since 1970-01-01T00:00:00Z; day, week from Monday and month follow timezone; total never starts again. Tokens and cost count in the cycle in which the attempt ends, a call in the cycle in which it ends.
             * @enum {unknown}
             */
            cycle: "hours" | "day" | "week" | "month" | "total";
            /** @description The length of a period when cycle is hours; null otherwise. */
            cycle_hours: number | null;
            /** @description false counts as usual without refusing calls. */
            enforce: boolean;
            /** @description At most 200 bytes, empty when there is none; null when managed_by is admin. */
            note: string | null;
            /** @description Whether the project, user or key was deleted or is disabled, so that the budget covers no calls. */
            target_missing: boolean;
            /**
             * Format: date-time
             * @description When the budget was created; null for a budget from the configuration file.
             */
            created_at: string | null;
            /**
             * Format: date-time
             * @description When the budget was last changed; null for a budget from the configuration file.
             */
            updated_at: string | null;
            /**
             * Format: date-time
             * @description The start of the current cycle.
             */
            cycle_start: string;
            /**
             * Format: date-time
             * @description The end of the current cycle, when the count starts again; null when cycle is total.
             */
            cycle_end: string | null;
            /**
             * Format: date-time
             * @description The instant the count began: cycle_start, or the latest reset when that is later.
             */
            counted_since: string;
            /** @description What was counted since counted_since, in the unit of cap, estimated included. For list_cost it may differ from list_cost_micros in GET /admin/v1/my/calls/stats, which selects calls by their start and holds no estimates. */
            used: number;
            /** @description What calls in progress are expected to use, in the unit of cap; it goes away when they end. */
            reserved: number;
            /** @description The part of used that is an estimate, because calls succeeded without reporting usage. */
            estimated: number;
            /** @description Attempts counted as 0 because they had no list cost in cap_currency; always 0 unless metric is list_cost. */
            unpriced_attempts: number;
            /** @description Calls let through since counted_since that the budget would have refused if enforce were true. */
            would_reject_calls: number;
            /** @description Whether used and reserved together have reached cap, as judged by the server; new calls are then refused when enforce is true. */
            cap_reached: boolean;
            /** @description Whether earlier usage is still being read from the count log, so that used is still too low. */
            backfilling: boolean;
            /**
             * @description Why a budget in list_cost cannot count cost now: pricing is not enabled, or currency is no longer cap_currency. Calls it covers are then refused as unpriced says when enforce is true. null when it counts.
             * @enum {unknown}
             */
            problem: "pricing_unavailable" | "currency_changed" | null;
        };
        /** @description A budget the current user shares with others, and its total count over all of them. */
        MySharedBudget: {
            /** @description The id written in the configuration file, or bud_ and random characters for a stored budget. It also names the budget in the message of a refused call. */
            id: string;
            /**
             * @description config for a budget from the configuration file, which only an edit of that file changes, store for one created through this API.
             * @enum {unknown}
             */
            origin: "config" | "store";
            /**
             * @description Who the budget belongs to, given by the route that created it and never changed later; admin for a budget from the configuration file.
             * @enum {unknown}
             */
            managed_by: "admin" | "member";
            /**
             * @description A shared budget is never changed by a member.
             * @constant
             */
            editable: false;
            /** @description The project the calls must name; null for a budget on every call of the gateway. */
            project: string | null;
            /** @description Which model names the budget covers, compared in any letter case with the whole name the caller uses: null for every model, a plain name for that model, a name with * where each * stands for any characters, or re: and an RE2 expression. A name that is only an alias of a covered model is not covered. Also null for an re: expression an administrator wrote; matched_models then still tells the models. */
            model_pattern: string | null;
            /** @description At most 20 of the model names in service now that the budget covers, one spelling per model, ordered by name without regard to letter case. Only models the current user may use. [] when it covers none of them; null when it covers every model. */
            matched_models: string[] | null;
            /** @description How many models matched_models has without its limit of 20; null when it is null. */
            matched_model_count: number | null;
            /**
             * @description What is counted. list_cost adds up the list_cost_micros of the attempts, the same amount as in GET /admin/v1/my/calls, and never what an account was charged. tokens adds up standard tokens, see token_weights, and not the plain token totals of calls. requests counts calls that succeeded or used tokens. A cache hit counts as one call without tokens and cost. Calls with an upstream key of the caller do not count in list_cost.
             * @enum {unknown}
             */
            metric: "list_cost" | "tokens" | "requests";
            /** @description The most the budget allows in one cycle, in the unit given by metric: micros of cap_currency for list_cost, standard tokens for tokens and calls for requests. 0 refuses every call. */
            cap: number;
            /** @description The currency of cap, used, reserved and estimated when metric is list_cost, fixed when the budget was made; null for the other metrics. When it differs from currency the display rate does not apply to this budget. */
            cap_currency: string | null;
            /**
             * @description How long one count lasts. hours are periods of cycle_hours since 1970-01-01T00:00:00Z; day, week from Monday and month follow timezone; total never starts again. Tokens and cost count in the cycle in which the attempt ends, a call in the cycle in which it ends.
             * @enum {unknown}
             */
            cycle: "hours" | "day" | "week" | "month" | "total";
            /** @description The length of a period when cycle is hours; null otherwise. */
            cycle_hours: number | null;
            /** @description false counts as usual without refusing calls. */
            enforce: boolean;
            /**
             * Format: date-time
             * @description The start of the current cycle.
             */
            cycle_start: string;
            /**
             * Format: date-time
             * @description The end of the current cycle, when the count starts again; null when cycle is total.
             */
            cycle_end: string | null;
            /**
             * Format: date-time
             * @description The instant the count began: cycle_start, or the latest reset when that is later.
             */
            counted_since: string;
            /** @description What was counted since counted_since, in the unit of cap, estimated included. For list_cost it may differ from list_cost_micros in GET /admin/v1/my/calls/stats, which selects calls by their start and holds no estimates. This and the other amounts are totals over everybody who shares the budget and are not split by user, key or call. */
            used: number;
            /** @description What calls in progress are expected to use, in the unit of cap; it goes away when they end. */
            reserved: number;
            /** @description The part of used that is an estimate, because calls succeeded without reporting usage. */
            estimated: number;
            /** @description Whether used and reserved together have reached cap, as judged by the server; new calls are then refused when enforce is true. */
            cap_reached: boolean;
            /**
             * @description Why a budget in list_cost cannot count cost now: pricing is not enabled, or currency is no longer cap_currency. Calls it covers are then refused as unpriced says when enforce is true. null when it counts.
             * @enum {unknown}
             */
            problem: "pricing_unavailable" | "currency_changed" | null;
        };
        CreateMyBudgetRequest: {
            /** @description A key of the current user. */
            key_id: string;
            /** @description Which model names the budget covers, compared in any letter case with the whole name the caller uses: null for every model, a plain name for that model, a name with * where each * stands for any characters, or re: and an RE2 expression. A name that is only an alias of a covered model is not covered. Spaces around it are dropped, and only spaces are refused. An expression must compile by itself, and compiled for the whole name it may have at most 1000 instructions. Whether a model of that name exists is not checked. */
            model_pattern?: string | null;
            /**
             * @description As in the answer; list_cost needs pricing to be enabled and is counted in the ledger currency of this moment.
             * @enum {unknown}
             */
            metric: "list_cost" | "tokens" | "requests";
            /** @description In the unit given by metric: micros of the ledger currency for list_cost, standard tokens for tokens and calls for requests. 0 refuses every call. */
            cap: number;
            /**
             * @description As in the answer.
             * @enum {unknown}
             */
            cycle: "hours" | "day" | "week" | "month" | "total";
            /** @description Needed when cycle is hours; absent or null otherwise. */
            cycle_hours?: number | null;
            /**
             * @description false counts without refusing calls.
             * @default true
             */
            enforce: boolean;
            /**
             * @description At most 200 bytes.
             * @default
             */
            note: string;
        };
        UpdateMyBudgetRequest: {
            id: string;
            /** @description In the unit given by metric: micros of cap_currency, standard tokens or calls. A cap below used refuses new calls at once. */
            cap?: number;
            /** @description false counts without refusing calls. */
            enforce?: boolean;
            /** @description At most 200 bytes. */
            note?: string;
        };
        LiveFrame: {
            /** @description The instant of this beat, RFC 3339 UTC with nine fractional digits. */
            snapshot_at: components["schemas"]["Instant"];
            /** @description waiting plus attempting. */
            in_flight: number;
            /** @description Calls that wait for a place on an account, not in flight. */
            queued: number;
            /** @description Calls in flight that hold no account, such as those waiting for the next round. */
            waiting: number;
            /** @description Calls with an attempt on an account. */
            attempting: number;
            /** @description Calls among attempting whose first answer byte has gone to the caller. */
            streaming: number;
            /** @description Calls that have a failed attempt and whose answer has not begun. */
            retrying: number;
            pulse: components["schemas"]["LivePulse"];
            /** @description What ended in the last window_s seconds. window_s counts from the start of the sampling that all administrators share, so the first frame of a page opened later may already have 10. */
            recent: components["schemas"]["LiveRecent"];
            /** @description The flows with the most calls that have not ended first. */
            flows: components["schemas"]["LiveFlow"][];
            /** @description The flows beyond the 200 in flows and their calls that have not ended. */
            omitted: components["schemas"]["LiveOmitted"];
        };
        MyLiveFrame: {
            /** @description The instant of this beat, RFC 3339 UTC with nine fractional digits. */
            snapshot_at: components["schemas"]["Instant"];
            /** @description waiting plus attempting, as every number here only of calls of the current user. */
            in_flight: number;
            /** @description Calls that wait for a place on an account, not in flight. */
            queued: number;
            /** @description Calls in flight that hold no account, such as those waiting for the next round. */
            waiting: number;
            /** @description Calls with an attempt on an account. */
            attempting: number;
            /** @description Calls among attempting whose first answer byte has gone to the caller. */
            streaming: number;
            /** @description Calls that have a failed attempt and whose answer has not begun. */
            retrying: number;
            pulse: components["schemas"]["LivePulse"];
            /** @description What ended in the last window_s seconds. window_s counts from the first beat after the first stream of the user connected, so the first frame has 0 and the same numbers whether or not anyone else is watching. */
            recent: components["schemas"]["LiveRecent"];
            /** @description The flows with the most calls that have not ended first. */
            flows: components["schemas"]["MyLiveFlow"][];
            /** @description The flows of the current user beyond the 200 in flows and their calls that have not ended. */
            omitted: components["schemas"]["LiveOmitted"];
        };
        /** @description The calls of one flow. An absent count is 0; the counts mean what those of the frame mean. */
        LiveFlow: {
            /** @description Null for calls without a project. */
            project: string | null;
            /** @description The model the caller asked for; null while it is not known. */
            model: string | null;
            /** @description Null for calls that hold no account now. */
            account: string | null;
            /** @default 0 */
            queued: number;
            /** @default 0 */
            waiting: number;
            /** @default 0 */
            attempting: number;
            /** @default 0 */
            streaming: number;
            /** @default 0 */
            retrying: number;
            /** @description As pulse of the frame, for this flow. An absent count is 0, and so is every count of an absent pulse. */
            pulse?: {
                /** @default 0 */
                started: number;
                /** @default 0 */
                released: number;
                /** @default 0 */
                switched: number;
                /** @default 0 */
                ended: number;
                /** @default 0 */
                recovered: number;
                /** @default 0 */
                not_recovered: number;
            };
        };
        /** @description The calls of one flow. An absent count is 0; the counts mean what those of the frame mean. */
        MyLiveFlow: {
            /** @description Null for calls without a project. */
            project: string | null;
            key_id: string;
            /** @description The model the caller asked for; null while it is not known. */
            model: string | null;
            /** @default 0 */
            queued: number;
            /** @default 0 */
            waiting: number;
            /** @default 0 */
            attempting: number;
            /** @default 0 */
            streaming: number;
            /** @default 0 */
            retrying: number;
            /** @description As pulse of the frame, for this flow. An absent count is 0, and so is every count of an absent pulse. */
            pulse?: {
                /** @default 0 */
                started: number;
                /** @default 0 */
                released: number;
                /** @default 0 */
                switched: number;
                /** @default 0 */
                ended: number;
                /** @default 0 */
                recovered: number;
                /** @default 0 */
                not_recovered: number;
            };
        };
        /** @description Calls to which this happened since the previous beat; all 0 on the first beat counted. */
        LivePulse: {
            /** @description Calls that began; one that began and ended between two beats counts only in ended. */
            started: number;
            /** @description Calls whose first answer byte went to the caller. */
            released: number;
            /** @description Calls that went on to another account. */
            switched: number;
            /** @description Calls that ended, without those refused while queued. */
            ended: number;
            /** @description Calls among ended that had a failed attempt and succeeded. */
            recovered: number;
            /** @description Calls among ended whose outcome is exhausted, stalled or deadline_exceeded, whether or not they had a failed attempt; the same calls as segment not_recovered of the finished calls. */
            not_recovered: number;
        };
        LiveRecent: {
            /** @description The whole seconds these numbers cover, growing from 0 to 10. */
            window_s: number;
            ended: number;
            recovered: number;
            not_recovered: number;
        };
        LiveOmitted: {
            flows: number;
            calls: number;
        };
        LiveBye: {
            /**
             * @description session_ended when the user or the session may not watch any more, shutting_down when the gateway stops.
             * @enum {string}
             */
            reason: "session_ended" | "shutting_down";
        };
    };
    responses: {
        /** @description Bad Request */
        400: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "bad_request" | "template_account" | "restore_unsupported" | "invalid_account" | "adapter_unavailable" | "unknown_preset" | "discovery_unsupported" | "key_depth_exceeded" | "invalid_scope" | "price_not_convertible";
                    };
                };
            };
        };
        /** @description Unauthorized */
        401: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "unauthorized" | "invalid_current_password";
                    };
                };
            };
        };
        /** @description Forbidden */
        403: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "cross_origin" | "remote_disabled" | "insecure_transport" | "banned" | "forbidden" | "password_change_required" | "browser_session_required";
                    };
                };
            };
        };
        /** @description Not Found */
        404: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "not_found" | "account_not_found" | "login_session_not_found" | "call_not_found" | "event_not_found";
                    };
                };
            };
        };
        /** @description Method Not Allowed */
        405: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "method_not_allowed";
                    };
                };
            };
        };
        /** @description Conflict */
        409: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "generation_changed" | "restore_in_progress" | "account_exists" | "account_changed" | "account_refused" | "login_in_progress" | "discovery_in_progress" | "already_initialized" | "last_admin_protected" | "name_conflict" | "config_read_only" | "user_not_disabled" | "key_not_active" | "key_limit_exceeded" | "too_many_budgets" | "revision_conflict" | "too_many_overrides";
                    };
                };
            };
        };
        /** @description Too Many Requests */
        429: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "login_sessions_full" | "rate_limited" | "live_streams_full";
                    };
                };
            };
        };
        /** @description Internal Server Error */
        500: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "internal_error" | "account_write_failed";
                    };
                };
            };
        };
        /** @description Bad Gateway */
        502: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "login_upstream_failed";
                    };
                };
            };
        };
        /** @description Service Unavailable */
        503: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "reload_unavailable" | "restore_unavailable" | "discovery_unavailable" | "ledger_unavailable" | "ledger_not_ready" | "ledger_failed" | "pricing_unavailable" | "budgets_unavailable" | "admin_uninitialized" | "auth_busy" | "live_unavailable";
                    };
                };
            };
        };
        /** @description Gateway Timeout */
        504: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"] & {
                    error?: {
                        /** @enum {unknown} */
                        code?: "reload_timeout";
                    };
                };
            };
        };
    };
    parameters: never;
    requestBodies: never;
    headers: never;
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    accounts: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Accounts"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    counters: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Counters"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    status: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Status"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    config: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Config"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    plugins: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Plugins"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    pricing: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Pricing"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    set_price_override: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["SetPriceOverrideRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PriceOverrideResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    delete_price_override: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["DeletePriceOverrideRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PriceOverrideResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    capabilities: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Capabilities"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
        };
    };
    account: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AccountDetail"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    clear_cooldown: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; unknown object fields are ignored. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["AccountRequest"];
            };
        };
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ClearCooldown"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    reset_breaker: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; unknown object fields are ignored. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["AccountRequest"];
            };
        };
        responses: {
            /** @description Operation result; HTTP 200 does not imply that the account has recovered. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ResetBreaker"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    restore: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; unknown object fields are ignored. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["AccountRequest"];
            };
        };
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Restore"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    refresh_models: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; unknown object fields are ignored. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["AccountRequest"];
            };
        };
        responses: {
            /** @description Operation result; HTTP 200 does not imply the model list was refreshed, read result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RefreshModels"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    reload: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Reload"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
            504: components["responses"]["504"];
        };
    };
    create_account: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate JSON names are rejected. Credentials and account settings are never echoed. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateAccountRequest"];
            };
        };
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
            504: components["responses"]["504"];
        };
    };
    update_account: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate JSON names are rejected. Credentials and account settings are never echoed. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateAccountRequest"];
            };
        };
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
            504: components["responses"]["504"];
        };
    };
    delete_account: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate JSON names are rejected. Credentials and account settings are never echoed. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["DeleteAccountRequest"];
            };
        };
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
            504: components["responses"]["504"];
        };
    };
    presets: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Presets"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    codex_login_start: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CodexLoginRequest"];
            };
        };
        responses: {
            /** @description Device login result; query status until terminal. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CodexLoginStarted"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            502: components["responses"]["502"];
            503: components["responses"]["503"];
        };
    };
    codex_login_relogin: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CodexReloginRequest"];
            };
        };
        responses: {
            /** @description Device login result; query status until terminal. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CodexLoginStarted"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            502: components["responses"]["502"];
            503: components["responses"]["503"];
        };
    };
    codex_login_status: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["LoginSessionRequest"];
            };
        };
        responses: {
            /** @description Device login result; query status until terminal. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CodexLoginStatus"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    codex_login_cancel: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["LoginSessionRequest"];
            };
        };
        responses: {
            /** @description Device login result; query status until terminal. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CodexLoginStatus"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    bootstrap: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected; passwords are never trimmed. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["BootstrapRequest"];
            };
        };
        responses: {
            /** @description First administrator initialized and bootstrap token file removed. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BootstrapResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    sign_in: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected; passwords are never trimmed. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["SignInRequest"];
            };
        };
        responses: {
            /** @description Session created; the answer sets the session cookie. */
            200: {
                headers: {
                    /** @description godwit_admin_session; Path=/admin; HttpOnly; SameSite=Lax; Max-Age=43200; Secure when the external transport is HTTPS. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SignInResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    sign_out: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Session removed when present; the answer clears the session cookie. The request body is ignored. */
            200: {
                headers: {
                    /** @description godwit_admin_session with an empty value and Max-Age=0. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SignOutResult"];
                };
            };
            400: components["responses"]["400"];
            403: components["responses"]["403"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    change_my_password: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected; passwords are never trimmed. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ChangePasswordRequest"];
            };
        };
        responses: {
            /** @description Password updated; must_change_password cleared and all active browser sessions revoked. */
            200: {
                headers: {
                    /** @description godwit_admin_session with an empty value and Max-Age=0. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChangePasswordResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_tokens: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Personal management API tokens owned by the current actor. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyTokensAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    create_my_token: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; omitting permissions freezes the holder's current full role permissions at issuance time. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateMyTokenRequest"];
            };
        };
        responses: {
            /** @description Personal management API token issued; plaintext is returned once only. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CreateMyTokenResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    revoke_my_token: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RevokeMyTokenRequest"];
            };
        };
        responses: {
            /** @description Personal management API token revoked. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RevokeMyTokenResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    calls: {
        parameters: {
            query?: {
                /** @description today, 7d, 30d, all, last:<n><s|m|h|d> or YYYY-MM-DD..YYYY-MM-DD; wins over start_time and end_time. Default window 7d. */
                period?: string;
                /** @description RFC 3339 instant with a date, a time with two-digit fields, zero to nine fractional digits with a dot, and Z or a numeric offset, inclusive. It is validated even when period is given, and a start later than the answer instant is rejected. */
                start_time?: string;
                /** @description RFC 3339 instant in the same literal form as start_time, exclusive. Alone, it must lie after the default window start of seven days before the answer instant. It is validated even when period is given. */
                end_time?: string;
                /** @description Digits only, at most 32; no process start instant. */
                call_id?: string;
                /** @description A project name, or none for calls without a project. */
                project?: string;
                /** @description The project a refused call declared, or none. */
                declared_project?: string;
                key_id?: string;
                session?: string;
                call_kind?: string;
                protocol?: string;
                ingress?: string;
                policy?: string;
                policy_source?: "header" | "model" | "standard" | "project";
                deadline_source?: "header" | "policy" | "kind" | "project";
                /** @description Compared by model key, case-insensitively. */
                model?: string;
                /** @description Matches a candidate model of any attempt. */
                candidate_model?: string;
                /** @description Matches an attempt account; for calls in flight also the account currently in use or the last failed one. */
                account?: string;
                adapter?: string;
                outcome?: "success" | "request_rejected" | "refused" | "result_invalid" | "exhausted" | "deadline_exceeded" | "stalled" | "internal_error" | "canceled";
                reason?: "retry_exhausted" | "no_sources";
                code?: string;
                stop?: "answered" | "cache_hit" | "refused" | "final_failure" | "failure_limit" | "retry_budget" | "round_limit" | "admission_full" | "adapter_full" | "wait_too_long" | "no_candidates" | "unsupported" | "deadline" | "stalled" | "caller_gone" | "internal_error";
                category?: "transient" | "source_dead" | "request_rejected" | "result_invalid";
                mark?: "pushback" | "unreached" | "skip_adapter" | "empty_reply" | "refused";
                admission?: "immediate" | "queued" | "rpm" | "none";
                skip_reason?: "cooling" | "model_cooling" | "credential_locked" | "breaker_open" | "breaker_probing" | "adapter_skipped" | "adapter_missing" | "adapter_failed" | "translator_missing" | "queue_full" | "queue_wait" | "rpm" | "removed" | "unusable" | "breaker_gate";
                /** @description running selects the calls in flight, ignores the time window and rejects every time parameter. */
                segment?: "first_try" | "recovered" | "not_recovered" | "other" | "undetermined" | "running";
                /** @description Only with segment=running; in_flight is waiting or attempting. */
                phase?: "queued" | "waiting" | "attempting" | "in_flight";
                /** @description The status returned to the caller. */
                status?: number;
                /** @description The upstream status of an attempt; attempt filters must hold on the same attempt. */
                upstream_status?: number;
                stream?: boolean;
                cache_hit?: boolean;
                direct_key?: boolean;
                /** @description queued_ms greater than 0. */
                queued?: boolean;
                /** @description waited_ms greater than 0. */
                waited?: boolean;
                /** @description failed_attempts greater than 0. */
                failed?: boolean;
                /** @description switches greater than 0. */
                switched?: boolean;
                /** @description true matches calls without a code; not with code. */
                code_missing?: boolean;
                /** @description Finished calls with this pricing_status. */
                pricing_status?: "priced" | "unpriced" | "no_usage" | "exempt";
                /** @description true matches finished calls with usage but without a usable cost record, false every other finished call. */
                cost_missing?: boolean;
                /** @description Matches calls whose list_unpriced equals the value; a call whose list_unpriced is null matches neither value. */
                list_unpriced?: boolean;
                /** @description An event ID from GET /admin/v1/events selects the calls that belong to that event; none selects the calls that belong to no event. A well-formed ID that matches no event gives an empty list. Calls whose events cannot be determined never match. Not none together with event_impact. */
                event?: string;
                /** @description Selects the calls with this impact in an event; together with event, in that same event. moved and still_waiting describe calls in flight and need segment=running to match. */
                event_impact?: "absorbed" | "waited" | "unsaved" | "other" | "moved" | "still_waiting";
                /** @description The measure to sort by; only with sort_by=usage. */
                measure?: string;
                /** @description Default start. For segment=running only start, duration, attempts, project and model. cost sorts by cost_micros and list_cost by list_cost_micros. null comes last in both orders, a lower bound compares by its value, and equal values are ordered by process_start and id in the same direction. */
                sort_by?: "start" | "end" | "duration" | "attempts" | "status" | "project" | "model" | "usage" | "cost" | "list_cost";
                /** @description Default desc. */
                order?: "asc" | "desc";
                offset?: number;
                /** @description Default 100. */
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CallsAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    calls_stats: {
        parameters: {
            query?: {
                /** @description today, 7d, 30d, all, last:<n><s|m|h|d> or YYYY-MM-DD..YYYY-MM-DD; wins over start_time and end_time. Default window 7d. */
                period?: string;
                /** @description RFC 3339 instant with a date, a time with two-digit fields, zero to nine fractional digits with a dot, and Z or a numeric offset, inclusive. It is validated even when period is given, and a start later than the answer instant is rejected. */
                start_time?: string;
                /** @description RFC 3339 instant in the same literal form as start_time, exclusive. Alone, it must lie after the default window start of seven days before the answer instant. It is validated even when period is given. */
                end_time?: string;
                /** @description Digits only, at most 32; no process start instant. */
                call_id?: string;
                /** @description A project name, or none for calls without a project. */
                project?: string;
                /** @description The project a refused call declared, or none. */
                declared_project?: string;
                key_id?: string;
                session?: string;
                call_kind?: string;
                protocol?: string;
                ingress?: string;
                policy?: string;
                policy_source?: "header" | "model" | "standard" | "project";
                deadline_source?: "header" | "policy" | "kind" | "project";
                /** @description Compared by model key, case-insensitively. */
                model?: string;
                /** @description Matches a candidate model of any attempt. */
                candidate_model?: string;
                /** @description Matches an attempt account. */
                account?: string;
                adapter?: string;
                outcome?: "success" | "request_rejected" | "refused" | "result_invalid" | "exhausted" | "deadline_exceeded" | "stalled" | "internal_error" | "canceled";
                reason?: "retry_exhausted" | "no_sources";
                code?: string;
                stop?: "answered" | "cache_hit" | "refused" | "final_failure" | "failure_limit" | "retry_budget" | "round_limit" | "admission_full" | "adapter_full" | "wait_too_long" | "no_candidates" | "unsupported" | "deadline" | "stalled" | "caller_gone" | "internal_error";
                category?: "transient" | "source_dead" | "request_rejected" | "result_invalid";
                mark?: "pushback" | "unreached" | "skip_adapter" | "empty_reply" | "refused";
                admission?: "immediate" | "queued" | "rpm" | "none";
                skip_reason?: "cooling" | "model_cooling" | "credential_locked" | "breaker_open" | "breaker_probing" | "adapter_skipped" | "adapter_missing" | "adapter_failed" | "translator_missing" | "queue_full" | "queue_wait" | "rpm" | "removed" | "unusable" | "breaker_gate";
                /** @description Only finished calls; segment=running and phase are rejected by this route. */
                segment?: "first_try" | "recovered" | "not_recovered" | "other" | "undetermined";
                /** @description The status returned to the caller. */
                status?: number;
                /** @description The upstream status of an attempt; attempt filters must hold on the same attempt. */
                upstream_status?: number;
                stream?: boolean;
                cache_hit?: boolean;
                direct_key?: boolean;
                /** @description queued_ms greater than 0. */
                queued?: boolean;
                /** @description waited_ms greater than 0. */
                waited?: boolean;
                /** @description failed_attempts greater than 0. */
                failed?: boolean;
                /** @description switches greater than 0. */
                switched?: boolean;
                /** @description true matches calls without a code; not with code. */
                code_missing?: boolean;
                /** @description Finished calls with this pricing_status. */
                pricing_status?: "priced" | "unpriced" | "no_usage" | "exempt";
                /** @description true matches finished calls with usage but without a usable cost record, false every other finished call. */
                cost_missing?: boolean;
                /** @description Matches calls whose list_unpriced equals the value; a call whose list_unpriced is null matches neither value. */
                list_unpriced?: boolean;
                /** @description An event ID from GET /admin/v1/events selects the calls that belong to that event; none selects the calls that belong to no event. A well-formed ID that matches no event gives an empty list. Calls whose events cannot be determined never match. Not none together with event_impact. */
                event?: string;
                /** @description Selects the calls with this impact in an event; together with event, in that same event. moved and still_waiting describe calls in flight and match no finished call. */
                event_impact?: "absorbed" | "waited" | "unsaved" | "other" | "moved" | "still_waiting";
                /** @description Groups the answer; without it the answer has no groups. A call with attempts on several accounts, adapters or failure categories is counted in each of them. */
                dimension?: "project" | "declared_project" | "model" | "key_id" | "policy" | "policy_source" | "outcome" | "code" | "account" | "adapter" | "category";
                /** @description A project name, compared byte for byte; none is rejected. Answers how long the calls of other projects (and calls naming no project) waited in account admission while this project was at its concurrency limit. Keeps the calls not of this project that have a kept admission or rpm wait that began while it was full, and counts only those waits, without wait buckets, so count, total_ms and max_ms cover the same samples as the quantiles. waits_partial is true when a call not of this project, before narrowing, has omitted waits, wait buckets, or a kept admission or rpm wait whose list of full projects was cut short without this project; an account group looks only at its own waits and buckets. With no sample, calls is 0, waits is {}, last_call_at is null and buckets is []. Not accepted by GET /admin/v1/calls. */
                while_full?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CallsStatsAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    call_detail: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CallDetail"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    live_stream: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Server-sent events, never compressed, with X-Accel-Buffering no. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "text/event-stream": components["schemas"]["LiveFrame"] | components["schemas"]["LiveBye"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            405: components["responses"]["405"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    events: {
        parameters: {
            query?: {
                /** @description Only events that involve this account. */
                account?: string;
                /** @description Only events that involve this model; the comparison ignores case. */
                model?: string;
                /** @description A project name, or none for events that affected calls without a project. */
                project?: string;
                /** @description true for events in progress, false for finished ones. */
                ongoing?: boolean;
                /** @description One value of comma-separated event kinds, at most five items, each one of quota_exhausted, rate_limited, upstream_down, credential_locked and slow_first_token. Empty items and spaces are rejected. */
                kind?: string;
                /** @description today, 7d, 30d, all, last:<n><s|m|h|d> or YYYY-MM-DD..YYYY-MM-DD; wins over start_time and end_time. Default window 7d. */
                period?: string;
                /** @description RFC 3339 instant with a date, a time with two-digit fields, zero to nine fractional digits with a dot, and Z or a numeric offset, inclusive. It is validated even when period is given, and a start later than the answer instant is rejected. */
                start_time?: string;
                /** @description RFC 3339 instant in the same literal form as start_time, exclusive. Alone, it must lie after the default window start of seven days before the answer instant. It is validated even when period is given. */
                end_time?: string;
                /** @description Default start. An event in progress sorts as ending at the answer instant. */
                sort_by?: "start" | "end";
                /** @description Default desc. */
                order?: "asc" | "desc";
                offset?: number;
                /** @description Default 100. */
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EventsAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    event_detail: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result; HTTP 200 does not imply restoration or reload success. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EventDetail"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_sources: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MySourcesAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_projects: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyProjectsAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_project: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyProject"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_calls: {
        parameters: {
            query?: {
                /** @description today, 7d, 30d, all, last:<n><s|m|h|d> or YYYY-MM-DD..YYYY-MM-DD; wins over start_time and end_time. Default window 7d. */
                period?: string;
                /** @description RFC 3339 instant with a date, a time with two-digit fields, zero to nine fractional digits with a dot, and Z or a numeric offset, inclusive. It is validated even when period is given, and a start later than the answer instant is rejected. */
                start_time?: string;
                /** @description RFC 3339 instant in the same literal form as start_time, exclusive. Alone, it must lie after the default window start of seven days before the answer instant. It is validated even when period is given. */
                end_time?: string;
                /** @description Digits only, at most 32; no process start instant. */
                call_id?: string;
                /** @description none for calls without a project, a project of the current user, or a former one named by a call of the current user. */
                project?: string;
                /** @description The project a refused call declared, or none. */
                declared_project?: string;
                /** @description A key of the current user, active or archived. */
                key_id?: string;
                session?: string;
                call_kind?: string;
                protocol?: string;
                ingress?: string;
                policy?: string;
                policy_source?: "header" | "model" | "standard" | "project";
                deadline_source?: "header" | "policy" | "kind" | "project";
                /** @description Compared by model key, case-insensitively. */
                model?: string;
                /** @description Matches a candidate model of any attempt. */
                candidate_model?: string;
                outcome?: "success" | "request_rejected" | "refused" | "result_invalid" | "exhausted" | "deadline_exceeded" | "stalled" | "internal_error" | "canceled";
                reason?: "retry_exhausted" | "no_sources";
                code?: string;
                stop?: "answered" | "cache_hit" | "refused" | "final_failure" | "failure_limit" | "retry_budget" | "round_limit" | "admission_full" | "adapter_full" | "wait_too_long" | "no_candidates" | "unsupported" | "deadline" | "stalled" | "caller_gone" | "internal_error";
                category?: "transient" | "source_dead" | "request_rejected" | "result_invalid";
                mark?: "pushback" | "unreached" | "skip_adapter" | "empty_reply" | "refused";
                admission?: "immediate" | "queued" | "rpm" | "none";
                /** @description running selects the calls in flight, ignores the time window and rejects every time parameter. */
                segment?: "first_try" | "recovered" | "not_recovered" | "other" | "undetermined" | "running";
                /** @description Only with segment=running; in_flight is waiting or attempting. */
                phase?: "queued" | "waiting" | "attempting" | "in_flight";
                /** @description The status returned to the caller. */
                status?: number;
                /** @description The upstream status of an attempt; attempt filters must hold on the same attempt. */
                upstream_status?: number;
                stream?: boolean;
                cache_hit?: boolean;
                direct_key?: boolean;
                /** @description queued_ms greater than 0. */
                queued?: boolean;
                /** @description waited_ms greater than 0. */
                waited?: boolean;
                /** @description failed_attempts greater than 0. */
                failed?: boolean;
                /** @description switches greater than 0. */
                switched?: boolean;
                /** @description true matches calls without a code; not with code. */
                code_missing?: boolean;
                /** @description true matches finished calls with usage but without a usable cost record, false every other finished call. */
                cost_missing?: boolean;
                /** @description Matches calls whose list_unpriced equals the value; a call whose list_unpriced is null matches neither value. */
                list_unpriced?: boolean;
                /** @description The measure to sort by; only with sort_by=usage. */
                measure?: string;
                /** @description Default start. For segment=running only start, duration, attempts, project and model. list_cost sorts by list_cost_micros. null comes last in both orders, a lower bound compares by its value, and equal values are ordered by process_start and id in the same direction. */
                sort_by?: "start" | "end" | "duration" | "attempts" | "status" | "project" | "model" | "usage" | "list_cost";
                /** @description Default desc. */
                order?: "asc" | "desc";
                offset?: number;
                /** @description Default 100. */
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyCallsAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_calls_stats: {
        parameters: {
            query?: {
                /** @description today, 7d, 30d, all, last:<n><s|m|h|d> or YYYY-MM-DD..YYYY-MM-DD; wins over start_time and end_time. Default window 7d. */
                period?: string;
                /** @description RFC 3339 instant with a date, a time with two-digit fields, zero to nine fractional digits with a dot, and Z or a numeric offset, inclusive. It is validated even when period is given, and a start later than the answer instant is rejected. */
                start_time?: string;
                /** @description RFC 3339 instant in the same literal form as start_time, exclusive. Alone, it must lie after the default window start of seven days before the answer instant. It is validated even when period is given. */
                end_time?: string;
                /** @description Digits only, at most 32; no process start instant. */
                call_id?: string;
                /** @description none for calls without a project, a project of the current user, or a former one named by a call of the current user. */
                project?: string;
                /** @description The project a refused call declared, or none. */
                declared_project?: string;
                /** @description A key of the current user, active or archived. */
                key_id?: string;
                session?: string;
                call_kind?: string;
                protocol?: string;
                ingress?: string;
                policy?: string;
                policy_source?: "header" | "model" | "standard" | "project";
                deadline_source?: "header" | "policy" | "kind" | "project";
                /** @description Compared by model key, case-insensitively. */
                model?: string;
                /** @description Matches a candidate model of any attempt. */
                candidate_model?: string;
                outcome?: "success" | "request_rejected" | "refused" | "result_invalid" | "exhausted" | "deadline_exceeded" | "stalled" | "internal_error" | "canceled";
                reason?: "retry_exhausted" | "no_sources";
                code?: string;
                stop?: "answered" | "cache_hit" | "refused" | "final_failure" | "failure_limit" | "retry_budget" | "round_limit" | "admission_full" | "adapter_full" | "wait_too_long" | "no_candidates" | "unsupported" | "deadline" | "stalled" | "caller_gone" | "internal_error";
                category?: "transient" | "source_dead" | "request_rejected" | "result_invalid";
                mark?: "pushback" | "unreached" | "skip_adapter" | "empty_reply" | "refused";
                admission?: "immediate" | "queued" | "rpm" | "none";
                /** @description Only finished calls; segment=running and phase are rejected by this route. */
                segment?: "first_try" | "recovered" | "not_recovered" | "other" | "undetermined";
                /** @description The status returned to the caller. */
                status?: number;
                /** @description The upstream status of an attempt; attempt filters must hold on the same attempt. */
                upstream_status?: number;
                stream?: boolean;
                cache_hit?: boolean;
                direct_key?: boolean;
                /** @description queued_ms greater than 0. */
                queued?: boolean;
                /** @description waited_ms greater than 0. */
                waited?: boolean;
                /** @description failed_attempts greater than 0. */
                failed?: boolean;
                /** @description switches greater than 0. */
                switched?: boolean;
                /** @description true matches calls without a code; not with code. */
                code_missing?: boolean;
                /** @description true matches finished calls with usage but without a usable cost record, false every other finished call. */
                cost_missing?: boolean;
                /** @description Matches calls whose list_unpriced equals the value; a call whose list_unpriced is null matches neither value. */
                list_unpriced?: boolean;
                /** @description Groups the answer; without it the answer has no groups. A call with attempts of several failure categories is counted in each of them. */
                dimension?: "project" | "declared_project" | "model" | "key_id" | "policy" | "policy_source" | "outcome" | "code" | "category";
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyCallsStatsAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_call: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyCallDetail"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_live_stream: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Server-sent events, never compressed, with X-Accel-Buffering no. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "text/event-stream": components["schemas"]["MyLiveFrame"] | components["schemas"]["LiveBye"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            405: components["responses"]["405"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_keys: {
        parameters: {
            query?: {
                /** @description true also lists disabled keys. Default false. */
                include_archived?: boolean;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyKeysAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    create_my_key: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateMyKeyRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedMyKey"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_key: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyKey"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    derive_my_key: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["DeriveKeyRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedMyKey"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    rotate_my_key: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["KeyIDRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedMyKey"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    narrow_my_key: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["KeyAccessRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyKey"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    disable_my_key: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["KeyIDRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DisableKeyResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    team_users: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamUsers"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    create_user: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateUserRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamUser"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    team_user: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamUser"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    change_user_role: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ChangeUserRoleRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamUser"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    reset_user_password: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UserPasswordRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamUser"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    enable_user: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UserPasswordRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamUser"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    disable_user: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UserIDRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamUser"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    change_user_access: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UserAccessRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamUser"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    team_groups: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamGroups"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    team_group: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamGroup"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    create_group: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateGroupRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamGroup"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    update_group: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateGroupRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamGroup"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    delete_group: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["NamedRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DeleteGroupResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    team_projects: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamProjects"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    team_project: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamProject"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    create_project: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ProjectSettingsRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamProject"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    update_project: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateProjectRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamProject"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    delete_project: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["NamedRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DeleteProjectResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    grant_project_member: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ProjectMemberRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["GrantMemberResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    revoke_project_member: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ProjectMemberRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RevokeMemberResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    team_keys: {
        parameters: {
            query?: {
                /** @description A user ID; only the keys of this user. An unknown ID gives an empty list. */
                owner?: string;
                /** @description true also lists disabled keys. Default false. */
                include_archived?: boolean;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamKeys"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    create_key: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateKeyRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedKey"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    team_key: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamKey"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    derive_key: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["DeriveKeyRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedKey"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    rotate_key: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["KeyIDRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedKey"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    change_key_access: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["KeyAccessRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TeamKey"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    disable_key: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["KeyIDRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DisableKeyResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    budgets: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BudgetsAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    create_budget: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateBudgetRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Budget"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    update_budget: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateBudgetRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Budget"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    delete_budget: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["BudgetIDRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DeleteBudgetResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    reset_budget: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["BudgetIDRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Budget"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    my_budgets: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyBudgetsAnswer"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    create_my_budget: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateMyBudgetRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyOwnBudget"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    update_my_budget: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateMyBudgetRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyOwnBudget"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    delete_my_budget: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["BudgetIDRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DeleteBudgetResult"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
    reset_my_budget: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description At most 65536 bytes; duplicate or unknown object fields are rejected. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["BudgetIDRequest"];
            };
        };
        responses: {
            /** @description Operation result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MyOwnBudget"];
                };
            };
            400: components["responses"]["400"];
            401: components["responses"]["401"];
            403: components["responses"]["403"];
            404: components["responses"]["404"];
            405: components["responses"]["405"];
            409: components["responses"]["409"];
            429: components["responses"]["429"];
            500: components["responses"]["500"];
            503: components["responses"]["503"];
        };
    };
}
