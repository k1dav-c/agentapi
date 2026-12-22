/**
 * Generated from lib/hub/hub-schema.json by scripts/hub-schema.ts (bun run
 * gen:api). Do not make direct changes to the file.
 */

export type paths = Record<string, never>;
export type webhooks = Record<string, never>;
export interface components {
    schemas: {
        AccountLimitHistory: {
            /**
             * Format: int64
             * @description How many days back the samples go.
             */
            days: number;
            /** @description The account's ID. */
            id: string;
            /** @description Each window's samples, in the order GET /api/accounts/limits has the windows. */
            windows: components["schemas"]["AccountLimitWindowHistory"][];
        };
        AccountLimitPoint: {
            /**
             * Format: date-time
             * @description When the hub took it.
             */
            observed_at: string;
            /**
             * Format: date-time
             * @description When that window reset: after it, until the next sample, nothing was used.
             */
            resets_at?: string;
            /** @description allowed, allowed_warning or rejected. */
            status?: string;
            /**
             * Format: double
             * @description How much was used, from 0 to 100.
             */
            used_percent?: number;
        };
        AccountLimitUser: {
            /** @description The Tendyard account it runs as there. */
            account?: string;
            /** @description The hub follows it now. */
            connected: boolean;
            /** @description The machine it runs on. */
            hostname?: string;
            /** @description The instance's ID. */
            id: string;
            /**
             * Format: date-time
             * @description When the hub last heard from it on this account.
             */
            last_seen: string;
            /** @description The instance's name. */
            name?: string;
        };
        AccountLimitWindow: {
            /** @description Which limit, as the agent names it (RateLimit.id of the instances' summaries). */
            id: string;
            /** @description Name to show, e.g. 5-hour limit. */
            label: string;
            /**
             * Format: date-time
             * @description When an instance last reported it.
             */
            observed_at: string;
            /** @description It reset since it was reported (resets_at passed): nothing of the new window is used yet, as far as the hub knows. */
            reset: boolean;
            /**
             * Format: date-time
             * @description When it resets.
             */
            resets_at?: string;
            /** @description allowed, allowed_warning or rejected, for agents that say (Claude Code, Antigravity CLI). */
            status?: string;
            /**
             * Format: double
             * @description How much of it is used, from 0 to 100, as last reported; missing when the agent doesn't say.
             */
            used_percent?: number;
            /**
             * Format: int64
             * @description How long the window is: it started this long before resets_at. Missing when no instance said.
             */
            window_seconds?: number;
        };
        AccountLimitWindowHistory: {
            /** @description Which limit. */
            id: string;
            /** @description Name to show. */
            label: string;
            /** @description Its samples, the oldest first: one when its value changed, at most one every 10 minutes (the latest of them), and the last before the days asked for, where the line starts. */
            samples: components["schemas"]["AccountLimitPoint"][];
        };
        AccountLimits: {
            /** @description The agent whose account it is: claude, codex, or for an inferred account the instances' agent type. */
            agent: string;
            /** @description The account's email address. */
            email?: string;
            /** @description The account's ID, as the instances' summaries have it (usage.account.id): the same on every machine. */
            id: string;
            /** @description The agent doesn't say which account it runs on (Antigravity CLI): the hub takes its instances on one machine for one account. */
            inferred?: boolean;
            /** @description The instances that last reported it, by machine and name. */
            instances: components["schemas"]["AccountLimitUser"][];
            /** @description What to call the account: its email address, else its organization; for an inferred one, the agent and the machine. */
            label: string;
            /**
             * Format: date-time
             * @description When a connected instance last reported the account.
             */
            last_seen?: string;
            /** @description The machines those instances run on, by name. */
            machines: string[];
            /** @description The Tendyard accounts (agentapi account) it runs as on the machines, such as default or work; empty for an agent without accounts. */
            names: string[];
            /**
             * Format: date-time
             * @description When an instance last reported any of its windows: its latest sample.
             */
            observed_at?: string;
            /** @description Its organization or workspace, when the agent names one. */
            organization?: string;
            /** @description Its plan as the agent names it (max, pro, plus, team, ...). */
            plan?: string;
            /** @description No instance reported its windows for a day: they may be out of date. */
            stale: boolean;
            /** @description Its usage limits now, the fullest first. */
            windows: components["schemas"]["AccountLimitWindow"][];
        };
        AccountLimitsBody: {
            /** @description The subscription accounts the instances run on, closest to a limit first; those without a sample for a day (stale) last. */
            accounts: components["schemas"]["AccountLimits"][];
        };
        ActivityBody: {
            days: components["schemas"]["ActivityDay"][];
            /** @description The first day the hub kept its activity, as YYYY-MM-DD in the time zone asked for: the days before it aren't counted. */
            since: string;
            /** @description The time zone of the days. */
            time_zone: string;
        };
        ActivityDay: {
            /** @description The day, as YYYY-MM-DD. */
            date: string;
            /** @description The tokens of the calls usd adds up. */
            tokens: components["schemas"]["SummaryTokens"];
            /**
             * Format: double
             * @description What the agents' sessions spent that day, API-equivalent at list prices; each scope once, the sessions machines' launchers report outside Tendyard included. AgentAPIs before 4.2 don't count.
             */
            usd: number;
            /**
             * Format: int64
             * @description How long the agents worked that day, as the hub saw it, each one's time added up.
             */
            work_seconds: number;
        };
        AddInstanceBody: {
            token?: string;
            url: string;
        };
        BackupStatus: {
            error?: string;
            /** Format: date-time */
            failing_since?: string;
            /** Format: date-time */
            last?: string;
        };
        ChangedEvent: {
            /** Format: date-time */
            time: string;
        };
        /**
         * Connection
         * @example connecting
         * @enum {string}
         */
        Connection: "connecting" | "connected" | "unreachable" | "stopped";
        /**
         * DispatchAction
         * @example start
         * @enum {string}
         */
        DispatchAction: "start" | "send" | "link_pr" | "stop";
        DispatchAssign: {
            agent?: string;
            host?: string;
        };
        DispatchBoard: {
            hosts: components["schemas"]["DispatchHost"][] | null;
            jobs: components["schemas"]["DispatchJob"][] | null;
        };
        DispatchClearJobsBody: {
            cleared: string[];
        };
        DispatchClearJobsRequest: {
            keys: string[];
        };
        DispatchCost: {
            /** Format: int64 */
            calls: number;
            /** Format: int64 */
            tasks: number;
            tokens: components["schemas"]["DispatchTokens"];
            /** Format: double */
            usd: number;
            /** Format: double */
            work_seconds: number;
        };
        DispatchCreateIssueRequest: {
            assign?: components["schemas"]["DispatchAssign"];
            body: string;
            labels?: string[] | null;
            repo: string;
            title: string;
        };
        DispatchCreateIssueResponse: {
            issue: components["schemas"]["GitHubIssue"];
            job?: components["schemas"]["DispatchJob"];
        };
        DispatchGitHubStatus: {
            connected: boolean;
            html_url?: string;
            install_url?: string;
            installations: components["schemas"]["DispatchInstallationStatus"][] | null;
            owner?: string;
            owner_type?: string;
            settings_url?: string;
            slug?: string;
        };
        DispatchHost: {
            /** Format: int64 */
            active: number;
            agentapi_version: string;
            agents: string[] | null;
            clone: boolean;
            credentials_available: boolean;
            default_agent: string;
            /** Format: int64 */
            heartbeat_seconds: number;
            hostname: string;
            hub_credentials: boolean;
            jobs: components["schemas"]["LauncherJobInfo"][] | null;
            /** Format: date-time */
            last_seen: string;
            /** Format: int64 */
            max_jobs: number;
            online: boolean;
            repos: string[] | null;
            stopped?: boolean;
            url: string;
        };
        DispatchHostsBody: {
            hosts: components["schemas"]["DispatchHost"][] | null;
        };
        DispatchInstallationStatus: {
            account: string;
            account_type?: string;
            avatar_url: string;
            /** Format: int64 */
            id: number;
            repository_selection: string;
            settings_url?: string;
        };
        DispatchIssuesBody: {
            issues: components["schemas"]["GitHubIssue"][] | null;
        };
        DispatchJob: {
            agent: string;
            /** Format: int64 */
            cost_comment_id?: number;
            /** Format: date-time */
            created_at: string;
            credentials: boolean;
            default_branch?: string;
            error?: string;
            host: string;
            instance_id: string;
            /** Format: int64 */
            issue: number;
            issue_url: string;
            key: string;
            messages?: components["schemas"]["DispatchMessage"][] | null;
            pr_url?: string;
            repo: string;
            /** Format: int64 */
            round: number;
            runs: components["schemas"]["DispatchRun"][] | null;
            state: components["schemas"]["DispatchJobState"];
            title?: string;
            /** Format: date-time */
            updated_at: string;
        };
        /**
         * DispatchJobState
         * @example starting
         * @enum {string}
         */
        DispatchJobState: "starting" | "working" | "review" | "failed" | "done" | "stopped";
        DispatchJobsBody: {
            jobs: components["schemas"]["DispatchJob"][] | null;
        };
        DispatchMessage: {
            agent: string;
            /** Format: date-time */
            at: string;
            author?: string;
            /** Format: int64 */
            comments?: number;
            review_state?: string;
            source: components["schemas"]["DispatchMessageSource"];
            text: string;
        };
        /**
         * DispatchMessageSource
         * @example hub
         * @enum {string}
         */
        DispatchMessageSource: "hub" | "review" | "comment";
        DispatchReposBody: {
            repos: components["schemas"]["GitHubRepo"][] | null;
        };
        DispatchRequest: {
            action: components["schemas"]["DispatchAction"];
            agent?: string;
            author?: string;
            comments?: components["schemas"]["DispatchReviewComment"][] | null;
            delivery_id?: string;
            dispatch_mode?: string;
            host?: string;
            /** Format: int64 */
            issue: number;
            message?: string;
            pr_url?: string;
            replace?: boolean;
            repo: string;
            review_state?: string;
        };
        DispatchResponse: {
            created: boolean;
            duplicate?: boolean;
            job: components["schemas"]["DispatchJob"];
        };
        DispatchReviewComment: {
            body: string;
            /** Format: int64 */
            line?: number;
            path: string;
        };
        DispatchRun: {
            agent: string;
            cost: components["schemas"]["DispatchCost"];
            end_reason?: string;
            /** Format: date-time */
            ended_at?: string;
            events?: components["schemas"]["DispatchCost"];
            host: string;
            instance_id: string;
            missed?: boolean;
            /** Format: int64 */
            round: number;
            seen?: components["schemas"]["DispatchSeen"];
            server_id?: string;
            /** Format: date-time */
            started_at: string;
        };
        DispatchSeen: {
            earlier: components["schemas"]["DispatchSpend"];
            hours?: components["schemas"]["DispatchSpendHour"][] | null;
            scope?: string;
            /** Format: double */
            work_seconds: number;
            /** Format: date-time */
            worked_until?: string;
        };
        DispatchSpend: {
            tokens: components["schemas"]["DispatchTokens"];
            /** Format: double */
            usd: number;
        };
        DispatchSpendHour: {
            /** Format: date-time */
            hour: string;
            tokens: components["schemas"]["DispatchTokens"];
            /** Format: double */
            usd: number;
        };
        DispatchTokens: {
            /** Format: int64 */
            cache_read: number;
            /** Format: int64 */
            cache_write: number;
            /** Format: int64 */
            input: number;
            /** Format: int64 */
            output: number;
        };
        /**
         * DriftKind
         * @example unknown
         * @enum {string}
         */
        DriftKind: "unknown" | "changed" | "undecodable" | "unexpected" | "log_unknown" | "log_undecodable" | "log_call";
        ErrorBody: {
            code: string;
            error: string;
            message: string;
        };
        Favorite: {
            id: string;
            text: string;
            title?: string;
        };
        FavoritesBody: {
            favorites: components["schemas"]["Favorite"][];
        };
        FleetDrift: {
            /** @description Each instance's protocol drift of the last 30 days, its runs added up, by instance, agent, version, kind and key. */
            entries: components["schemas"]["FleetDriftEntry"][];
        };
        FleetDriftEntry: {
            /** @description The agent type whose CLI sent it or wrote the log. */
            agent: string;
            /**
             * Format: int64
             * @description How often the instance saw it in the last 30 days, its runs added up.
             */
            count: number;
            /**
             * Format: date-time
             * @description When it was first seen, of the runs kept.
             */
            first_seen: string;
            /** @description The instance that reported it. */
            instance_id: string;
            /** @description What wasn't understood, short. */
            key: string;
            /** @description What wasn't understood, as the summary's drift has it. */
            kind: components["schemas"]["DriftKind"];
            /**
             * Format: date-time
             * @description When it was last seen.
             */
            last_seen: string;
            /** @description The agent CLI's version; missing when it didn't say. */
            version?: string;
        };
        ForgetBody: {
            ids: string[];
        };
        GitHubIssue: {
            body: string;
            html_url: string;
            labels: components["schemas"]["GitHubLabel"][] | null;
            /** Format: int64 */
            number: number;
            pull_request?: components["schemas"]["GitHubPullRequestRef"];
            state: string;
            title: string;
            user: components["schemas"]["GitHubUser"];
        };
        GitHubLabel: {
            name: string;
        };
        GitHubPullRequestRef: {
            url?: string;
        };
        GitHubRepo: {
            default_branch: string;
            full_name: string;
            html_url: string;
            private: boolean;
            /** Format: date-time */
            pushed_at?: string;
            /** Format: date-time */
            updated_at?: string;
        };
        GitHubUser: {
            login: string;
        };
        HeartbeatEvent: {
            /** Format: date-time */
            time: string;
        };
        HubEvents: {
            activity: components["schemas"]["ChangedEvent"];
            backup: components["schemas"]["BackupStatus"];
            dispatch: components["schemas"]["DispatchBoard"];
            drift: components["schemas"]["FleetDrift"];
            favorites: components["schemas"]["FavoritesBody"];
            heartbeat: components["schemas"]["HeartbeatEvent"];
            instance: components["schemas"]["Instance"];
            instances: components["schemas"]["InstanceList"];
            limits: components["schemas"]["ChangedEvent"];
            removed: components["schemas"]["RemovedEvent"];
            usage: components["schemas"]["ChangedEvent"];
        };
        /** @description The limits of what the hub takes; the page's generated types have their values (hubLimits). */
        HubLimits: {
            /**
             * @description The longest favorite ID.
             * @constant
             */
            max_favorite_id: 64;
            /**
             * @description The longest favorite text, in characters.
             * @constant
             */
            max_favorite_text: 20000;
            /**
             * @description The longest favorite title, in characters.
             * @constant
             */
            max_favorite_title: 100;
            /**
             * @description The most favorites the hub keeps.
             * @constant
             */
            max_favorites: 100;
            /**
             * @description The longest group name, in characters.
             * @constant
             */
            max_group_name: 40;
            /**
             * @description The most model providers the hub keeps.
             * @constant
             */
            max_providers: 50;
            /**
             * @description The oldest Tendyard release the hub supports on an instance; the page marks an older one unsupported.
             * @constant
             */
            min_instance_version: "5.20.0";
        };
        Instance: {
            agent_type: string;
            agentapi_version?: string;
            /** Format: date-time */
            changed_at?: string;
            connection: components["schemas"]["Connection"];
            cwd?: string;
            error?: string;
            group?: string;
            /** Format: int64 */
            heartbeat_seconds?: number;
            hostname?: string;
            id: string;
            /** Format: date-time */
            last_seen: string;
            muted?: string;
            name?: string;
            /** Format: int64 */
            pid?: number;
            /** Format: int64 */
            pin?: number;
            /** Format: int64 */
            port?: number;
            server_id: string;
            source: components["schemas"]["Source"];
            state: components["schemas"]["State"];
            /** @description The instance's latest summary: SummaryBody of the AgentAPI's schema (openapi.json). */
            summary?: {
                [key: string]: unknown;
            };
            transport: components["schemas"]["Transport"];
            url?: string;
            work?: components["schemas"]["WorkTime"];
            workspace_url?: string;
        };
        InstanceChange: {
            group?: string;
            muted?: boolean;
            pinned?: boolean;
        };
        InstanceList: {
            hub_version: string;
            instances: components["schemas"]["Instance"][];
        };
        JoinCodeBody: {
            code: string;
            /** Format: date-time */
            expires_at: string;
            machine?: string;
        };
        JoinCodeRequest: {
            machine?: string;
        };
        JoinInfo: {
            secret?: string;
            secret_shown: boolean;
            urls: components["schemas"]["JoinURL"][];
        };
        JoinURL: {
            interface?: string;
            url: string;
        };
        LauncherJobInfo: {
            agent: string;
            branch: string;
            credentials?: string;
            default_branch: string;
            error?: string;
            instance_id: string;
            key: string;
            /** Format: int64 */
            pid?: number;
            /** Format: int64 */
            port: number;
            /** Format: int64 */
            run: number;
            server_id?: string;
            /** Format: date-time */
            started_at: string;
            state: components["schemas"]["LauncherJobState"];
            worktree: string;
        };
        /**
         * LauncherJobState
         * @example starting
         * @enum {string}
         */
        LauncherJobState: "starting" | "running" | "restarting" | "failed" | "stopping";
        MachineStatus: {
            fingerprint?: string;
            /** Format: date-time */
            issued_at?: string;
            /** Format: date-time */
            last_used?: string;
            name: string;
            /** Format: date-time */
            revoked_at?: string;
            /** @enum {string} */
            state: "own_key" | "shared_secret" | "revoked";
            /** Format: date-time */
            usage_reported_at?: string;
        };
        MachineUsage: {
            /** @description The machine. */
            machine: string;
            /**
             * Format: date-time
             * @description When its launcher last reported.
             */
            reported_at: string;
            /** @description Its scopes with spend or tokens in the last 7 days, from the launcher's reports of the last 15 minutes. */
            scopes: components["schemas"]["MachineUsageScope"][];
        };
        MachineUsageBody: {
            /** @description The machines whose launcher reports their usage, by name. */
            machines: components["schemas"]["MachineUsage"][];
        };
        MachineUsageScope: {
            /** @description The agent: claude, codex or pi. */
            agent: string;
            /** @description The tokens of the last 24 hours. */
            day_tokens: components["schemas"]["SummaryTokens"];
            /**
             * Format: double
             * @description API-equivalent cost in USD of the last 24 hours.
             */
            day_usd: number;
            /** @description The working directory's name. */
            directory: string;
            /** @description No Tendyard instance ever reported the scope: sessions run outside Tendyard. */
            outside: boolean;
            /** @description The scope, as the summaries' spend has it. */
            scope: string;
            /** @description The tokens of the last 7 days. */
            week_tokens: components["schemas"]["SummaryTokens"];
            /**
             * Format: double
             * @description API-equivalent cost in USD of the last 7 days.
             */
            week_usd: number;
        };
        MachinesBody: {
            machines: components["schemas"]["MachineStatus"][];
            /** @enum {string} */
            shared_secret: "accepted" | "refused" | "none";
        };
        Model: {
            /** @description Model ID the provider's API takes. */
            id: string;
            /** @description Name to show; the ID when empty. */
            name?: string;
        };
        ModelPrice: {
            /**
             * Format: double
             * @description USD per million input tokens read from the prompt cache.
             */
            cache_read: number;
            /**
             * Format: double
             * @description USD per million input tokens written to the prompt cache.
             */
            cache_write: number;
            /**
             * Format: double
             * @description USD per million uncached input tokens.
             */
            input: number;
            /**
             * Format: double
             * @description USD per million output tokens, thinking included.
             */
            output: number;
            /** @description Where the price comes from: manual, or openrouter:<model> for an OpenRouter model's list price. */
            source?: string;
        };
        OpenRouterModel: {
            /** @description The OpenRouter model ID, e.g. moonshotai/kimi-k3. */
            id: string;
            /** @description OpenRouter's name of the model. */
            name: string;
            /** @description The model's list price on OpenRouter, in USD per million tokens. */
            price: components["schemas"]["ModelPrice"];
        };
        OpenRouterModels: {
            /**
             * Format: date-time
             * @description When the hub got the list they come from.
             */
            fetched_at?: string;
            /** @description The models whose ID or name has every word of the query, in OpenRouter's order, at most 50. */
            models: components["schemas"]["OpenRouterModel"][];
        };
        PinsBody: {
            ids: string[];
        };
        PinsConflict: {
            code: string;
            error: string;
            ids: string[];
            message: string;
        };
        PriceStatus: {
            /** @description The hub looks the prices up on OpenRouter. */
            enabled: boolean;
            /** @description Why the last try to get the list failed; the hub keeps the list it had. */
            error?: string;
            /**
             * Format: date-time
             * @description When the hub last got OpenRouter's list; missing before it got one.
             */
            fetched_at?: string;
            /**
             * Format: int64
             * @description How many models with prices the hub's copy of the list has.
             */
            models: number;
        };
        ProviderChange: {
            /** @description Base URL for Claude Code when it isn't base_url without /v1. */
            anthropic_base_url?: string;
            /** @description The provider's API key; missing keeps it at unchanged endpoints, empty removes it. */
            api_key?: string;
            /** @description Base URL of the provider's API, e.g. https://gateway.example.com/v1. Codex calls <base_url>/responses; Claude Code calls the same URL without /v1, plus /v1/messages. */
            base_url: string;
            /** @description Identifies the provider: lowercase letters, digits, - and _. */
            id: string;
            /** @description Models to offer; when empty, those the provider lists at <base_url>/models. */
            models?: components["schemas"]["Model"][];
            /** @description Name to show; the ID when empty. */
            name?: string;
            /** @description The price picked for a model, by its ID: an OpenRouter model ID, or none; missing keeps the provider's choices, an empty object removes them. */
            openrouter?: {
                [key: string]: string;
            };
        };
        ProviderCheck: {
            /** @description Base URL for Claude Code when it isn't base_url without /v1. */
            anthropic_base_url?: string;
            /** @description The key to check with; missing uses the saved one at unchanged endpoints. */
            api_key?: string;
            /** @description Base URL of the provider's API, e.g. https://gateway.example.com/v1. Codex calls <base_url>/responses; Claude Code calls the same URL without /v1, plus /v1/messages. */
            base_url: string;
            /** @description Identifies the provider: lowercase letters, digits, - and _. */
            id: string;
            /** @description Models to offer; when empty, those the provider lists at <base_url>/models. */
            models?: components["schemas"]["Model"][];
            /** @description Name to show; the ID when empty. */
            name?: string;
        };
        ProviderCheckResult: {
            /**
             * Format: int64
             * @description How long the provider took to answer, in milliseconds.
             */
            latency_ms: number;
            /** @description The models the provider lists at <base_url>/models. */
            models: components["schemas"]["Model"][];
        };
        ProviderModelPrice: {
            /**
             * @description auto: the OpenRouter model whose name matches; chosen: the one picked in the editor; none: no price, as picked.
             * @enum {string}
             */
            choice: "auto" | "chosen" | "none";
            /** @description The provider's model ID. */
            model: string;
            /** @description The model's name to show, if the provider gives it one. */
            name?: string;
            /** @description The OpenRouter model whose price it is; missing without one (auto found none, or none was picked). */
            openrouter?: string;
            /** @description OpenRouter's name of that model. */
            openrouter_name?: string;
            /** @description The price, USD per million tokens; missing without one, or when the chosen model isn't in the hub's copy of OpenRouter's list. */
            price?: components["schemas"]["ModelPrice"];
        };
        ProviderView: {
            /** @description Base URL for Claude Code when it isn't base_url without /v1. */
            anthropic_base_url?: string;
            /** @description Base URL of the provider's API, e.g. https://gateway.example.com/v1. Codex calls <base_url>/responses; Claude Code calls the same URL without /v1, plus /v1/messages. */
            base_url: string;
            /** @description The provider has an API key, which the hub doesn't show. */
            has_key: boolean;
            /** @description Identifies the provider: lowercase letters, digits, - and _. */
            id: string;
            /** @description The price of each of the provider's models: those it defines, else those it listed at the last price refresh, then those with a choice. */
            model_prices: components["schemas"]["ProviderModelPrice"][];
            /** @description Models to offer; when empty, those the provider lists at <base_url>/models. */
            models?: components["schemas"]["Model"][];
            /** @description Name to show; the ID when empty. */
            name?: string;
            /** @description The price picked for a model, by its ID: an OpenRouter model ID, or none for no price. A model without one is matched by name (auto). */
            openrouter?: {
                [key: string]: string;
            };
        };
        ProvidersBody: {
            /** @description Where the hub's copy of OpenRouter's prices stands. */
            prices: components["schemas"]["PriceStatus"];
            providers: components["schemas"]["ProviderView"][];
            /** @description The hub's opaque optimistic-concurrency token for the provider list. */
            revision: string;
        };
        ProvidersChange: {
            providers: components["schemas"]["ProviderChange"][];
            /** @description The revision returned by the client's latest provider-list read. */
            revision: string;
        };
        PushDevice: {
            /** Format: date-time */
            created_at: string;
            /**
             * Format: date-time
             * @description When the device's session ends, and the hub stops pushing to it; missing for none.
             */
            expires_at?: string;
            /** @description Push when an agent finishes a task, not only when it needs you. */
            finished: boolean;
            /** @description The groups whose agents are pushed ("" for the ungrouped ones); with pinned false, none is every agent. */
            groups: string[];
            /** @description The device's ID: the start of its endpoint's SHA-256, in hex. */
            id: string;
            /** @description Push the issues' work: a pull request opened, a job failed, a job done. */
            issues: boolean;
            label?: string;
            /** @description Why its push service last refused one, until it takes the next. */
            last_error?: string;
            /** Format: date-time */
            last_error_at?: string;
            /**
             * Format: date-time
             * @description When its push service last took a push.
             */
            last_sent_at?: string;
            /** @description Push the pinned agents, besides those of groups. */
            pinned: boolean;
            /** @description When nothing is pushed to the device; missing for never. */
            quiet_hours?: components["schemas"]["QuietHours"];
            /**
             * Format: date-time
             * @description When a signed-in page on the device last told the hub.
             */
            renewed_at?: string;
        };
        PushDevicesBody: {
            devices: components["schemas"]["PushDevice"][];
        };
        PushEndpointBody: {
            endpoint: string;
        };
        PushInfo: {
            /** @description The hub's VAPID public key, base64url: the applicationServerKey a browser subscribes with. */
            public_key: string;
        };
        PushPrefsChange: {
            finished?: boolean;
            groups?: string[];
            issues?: boolean;
            pinned?: boolean;
            /** @description The quiet hours; {} removes them. */
            quiet_hours?: components["schemas"]["QuietHours"];
        };
        PushSubscribeBody: {
            /** @description Push is being turned on here: a device removed from the settings (DELETE /api/push/devices/{id}) is added again; without it, its renewal is 410. */
            enable?: boolean;
            /** @description The push service's URL for this browser (https). */
            endpoint: string;
            keys: components["schemas"]["WebPushKeys"];
            /** @description What the device is, as the page names it (such as iPhone · Home Screen); at most 60 characters. */
            label?: string;
        };
        QuietHours: {
            /**
             * @description When it ends, HH:MM.
             * @example 08:00
             */
            end: string;
            /**
             * @description When the quiet starts, HH:MM.
             * @example 22:00
             */
            start: string;
            /**
             * @description The IANA time zone the times are in, such as Asia/Taipei.
             * @example Asia/Taipei
             */
            time_zone: string;
        };
        RemovedEvent: {
            id: string;
        };
        RevokeSessionsBody: {
            authenticated: boolean;
            /**
             * Format: int64
             * @description How many push devices whose sessions ended the hub stopped pushing to.
             */
            ended_devices: number;
        };
        SessionBody: {
            authenticated: boolean;
        };
        SignInBody: {
            token: string;
        };
        SignOutBody: {
            /** @description This browser's push endpoint: the hub stops pushing to it. */
            endpoint?: string;
        };
        /**
         * Source
         * @example webhook
         * @enum {string}
         */
        Source: "webhook" | "manual";
        /**
         * State
         * @example needs-you
         * @enum {string}
         */
        State: "needs-you" | "working" | "unread" | "idle" | "muted" | "connecting" | "unreachable" | "stopped";
        SummaryTokens: {
            /**
             * Format: int64
             * @description Input tokens read from the prompt cache.
             */
            cache_read: number;
            /**
             * Format: int64
             * @description Input tokens written to the prompt cache, the five-minute and one-hour caches together.
             */
            cache_write: number;
            /**
             * Format: int64
             * @description Uncached input tokens.
             */
            input: number;
            /**
             * Format: int64
             * @description Output tokens, thinking included.
             */
            output: number;
            /**
             * Format: int64
             * @description The sum of input, output, cache_write and cache_read.
             */
            total: number;
        };
        /**
         * Transport
         * @example native
         * @enum {string}
         */
        Transport: "native";
        UsageDay: {
            /** @description The day, YYYY-MM-DD. */
            date: string;
            /** @description The day's figures of each series with any, by key. */
            series?: components["schemas"]["UsagePoint"][] | null;
            /** @description The tokens of the calls usd adds up. */
            tokens: components["schemas"]["SummaryTokens"];
            /**
             * Format: double
             * @description API-equivalent cost in USD at list prices; each scope once.
             */
            usd: number;
            /**
             * Format: int64
             * @description How long the agents worked, as the hub saw it, each one's time added up. Not split by provider or model.
             */
            work_seconds: number;
        };
        UsageFigures: {
            /** @description The tokens of the calls usd adds up. */
            tokens: components["schemas"]["SummaryTokens"];
            /**
             * Format: double
             * @description API-equivalent cost in USD at list prices; each scope once.
             */
            usd: number;
            /**
             * Format: int64
             * @description How long the agents worked, as the hub saw it, each one's time added up. Not split by provider or model.
             */
            work_seconds: number;
        };
        UsageHistory: {
            /** @description What series split the days: agent, type, machine, provider, model or group; missing for none. */
            by?: string;
            /** @description Each day of the range, the earliest first. */
            days: components["schemas"]["UsageDay"][];
            /** @description The first day, YYYY-MM-DD. */
            from: string;
            /** @description The range: 7d, 30d, 90d or 365d (the last days, today included), month (this month) or year (this year). */
            range: string;
            /** @description The series of by, the most spent first, then the most tokens, then the most work; none without by. */
            series: components["schemas"]["UsageSeries"][];
            /** @description The first day the hub has any usage of, YYYY-MM-DD in the time zone; empty when it has none. */
            since: string;
            /** @description The time zone of the days. */
            time_zone: string;
            /** @description The last day, today, YYYY-MM-DD. */
            to: string;
            /** @description The figures of the whole range. */
            totals: components["schemas"]["UsageFigures"];
        };
        UsagePoint: {
            /** @description The series' key. */
            key: string;
            /** @description The tokens of the calls usd adds up. */
            tokens: components["schemas"]["SummaryTokens"];
            /**
             * Format: double
             * @description API-equivalent cost in USD at list prices; each scope once.
             */
            usd: number;
            /**
             * Format: int64
             * @description How long the agents worked, as the hub saw it, each one's time added up. Not split by provider or model.
             */
            work_seconds: number;
        };
        UsageSeries: {
            /** @description What identifies the series: the agent's machine and name (machine/name), the agent type, the machine, the provider's ID (default for the agent's own), the model or the group; empty when not reported (no group, a model an older instance didn't say). */
            key: string;
            /** @description The series' name: the agent's name, the agent type's display name, else the key. */
            label: string;
            /** @description The agent's machine, for by=agent. */
            machine?: string;
            /** @description For by=agent: sessions run outside Tendyard in a directory of the machine, which its launcher reported (the key is machine/outside/agent/directory). */
            outside?: boolean;
            /** @description The tokens of the calls usd adds up. */
            tokens: components["schemas"]["SummaryTokens"];
            /**
             * Format: double
             * @description API-equivalent cost in USD at list prices; each scope once.
             */
            usd: number;
            /**
             * Format: int64
             * @description How long the agents worked, as the hub saw it, each one's time added up. Not split by provider or model.
             */
            work_seconds: number;
        };
        WebPushKeys: {
            /** @description The browser's 16-byte authentication secret, base64url. */
            auth: string;
            /** @description The browser's P-256 public key, uncompressed, base64url. */
            p256dh: string;
        };
        WorkTime: {
            /** Format: int64 */
            last_24h_seconds: number;
            /** Format: int64 */
            last_7d_seconds: number;
            /** Format: date-time */
            working_since?: string;
        };
        WrappedAgent: {
            /** @description The agent type: claude, codex, pi, agy, custom, or other for one the hub doesn't know. */
            agent: string;
            /**
             * Format: double
             * @description Its instances' spend.
             */
            usd: number;
            /**
             * Format: int64
             * @description Its instances' work.
             */
            work_seconds: number;
        };
        WrappedBestMonth: {
            /**
             * Format: int64
             * @description The month, 1 for January.
             */
            month: number;
            /**
             * Format: int64
             * @description Its work.
             */
            work_seconds: number;
        };
        WrappedBestWeekday: {
            /**
             * Format: int64
             * @description The day of the week, 0 for Sunday.
             */
            weekday: number;
            /**
             * Format: int64
             * @description Its work.
             */
            work_seconds: number;
        };
        WrappedBody: {
            /**
             * Format: int64
             * @description The days with work.
             */
            active_days: number;
            /** @description Each agent type's work and spend from the breakdown, the most work first. */
            agents: components["schemas"]["WrappedAgent"][];
            /** @description The month with the most work, the earliest of equal ones; null without work. */
            best_month: components["schemas"]["WrappedBestMonth"] | null;
            /** @description The day of the week with the most work, the earliest of equal ones from Sunday; null without work. */
            best_weekday: components["schemas"]["WrappedBestWeekday"] | null;
            /** @description The first day of the breakdown by agent, project and dispatch, as YYYY-MM-DD; empty before the hub recorded any. */
            breakdown_since: string;
            /** @description The day with the most work, the earliest of equal ones; null without work. */
            busiest_day: components["schemas"]["WrappedDay"] | null;
            /**
             * Format: int64
             * @description The days with work in a row up to today, or up to yesterday while today has none; 0 for a year past.
             */
            current_streak: number;
            /** @description Each day counted, from from to to. */
            days: components["schemas"]["WrappedDay"][];
            /** @description What the issue dispatch did in the breakdown's days. */
            dispatch: components["schemas"]["WrappedDispatch"];
            /** @description The first day counted, as YYYY-MM-DD: January 1st, or the day the hub began keeping its activity if later. Empty when no day of the year is counted. */
            from: string;
            /**
             * Format: int64
             * @description How many projects worked in the breakdown's days.
             */
            instances: number;
            /** @description The longest run of days with work, the earliest of equal ones. */
            longest_streak: components["schemas"]["WrappedStreak"];
            /** @description Each month's totals, January first: always 12. */
            months: components["schemas"]["WrappedMonth"][];
            /** @description The projects (instances by name) with the most work from the breakdown, at most 5. */
            projects: components["schemas"]["WrappedProject"][];
            /** @description The first day the hub kept its activity, as GET /api/activity has it. */
            since: string;
            /** @description The time zone of the days. */
            time_zone: string;
            /** @description The last day counted, as YYYY-MM-DD: December 31st, or today in the current year. Empty when no day of the year is counted. */
            to: string;
            /** @description The tokens of the calls usd adds up. */
            tokens: components["schemas"]["SummaryTokens"];
            /**
             * Format: double
             * @description What the agents' sessions spent in the days counted, API-equivalent at list prices.
             */
            usd: number;
            /** @description Each day of the week's work, Sunday first: always 7. */
            weekdays: components["schemas"]["WrappedWeekday"][];
            /**
             * Format: int64
             * @description How long the agents worked in the days counted, each one's time added up.
             */
            work_seconds: number;
            /**
             * Format: int64
             * @description The year.
             */
            year: number;
        };
        WrappedDay: {
            /** @description The day, as YYYY-MM-DD. */
            date: string;
            /**
             * Format: int64
             * @description Its work.
             */
            work_seconds: number;
        };
        WrappedDispatch: {
            /**
             * Format: int64
             * @description The jobs that started work on an issue (each round once).
             */
            issues: number;
            /**
             * Format: int64
             * @description The jobs that ended done with a pull request: a pull request closed, which the hub can't tell from merged, or a job stopped from the hub.
             */
            merged: number;
            /**
             * Format: int64
             * @description The pull requests the jobs opened.
             */
            pull_requests: number;
        };
        WrappedMonth: {
            /**
             * Format: double
             * @description Its spend.
             */
            usd: number;
            /**
             * Format: int64
             * @description Its work.
             */
            work_seconds: number;
        };
        WrappedProject: {
            /** @description The instances' name, or the ID of one without. */
            name: string;
            /**
             * Format: double
             * @description Its spend.
             */
            usd: number;
            /**
             * Format: int64
             * @description Its work.
             */
            work_seconds: number;
        };
        WrappedStreak: {
            /**
             * Format: int64
             * @description How many days in a row; 0 for none.
             */
            days: number;
            /** @description Its first day, as YYYY-MM-DD; empty for none. */
            from: string;
            /** @description Its last day, as YYYY-MM-DD; empty for none. */
            to: string;
        };
        WrappedWeekday: {
            /**
             * Format: int64
             * @description Its work.
             */
            work_seconds: number;
        };
    };
    responses: never;
    parameters: never;
    requestBodies: never;
    headers: never;
    pathItems: never;
}
export type $defs = Record<string, never>;
export type operations = Record<string, never>;

// hubLimits are the values of HubLimits: the limits of what the hub takes.
export const hubLimits = {
  max_favorite_id: 64,
  max_favorite_text: 20000,
  max_favorite_title: 100,
  max_favorites: 100,
  max_group_name: 40,
  max_providers: 50,
  min_instance_version: "5.20.0",
} as const satisfies components["schemas"]["HubLimits"];
