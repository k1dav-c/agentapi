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
        Batch: {
            rows: components["schemas"]["Row"][];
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
        Event: {
            /** @description The agent type it is about. */
            agent?: components["schemas"]["InsightsAgent"];
            /** @description phone or desktop, by the page's width and pointer. */
            device?: components["schemas"]["InsightsDevice"];
            /**
             * Format: int64
             * @description How long it took, in milliseconds, where the event has one.
             */
            duration_ms?: number;
            /** @description A short code for the error, where the event has one. */
            error?: components["schemas"]["InsightsErrorCode"];
            /** @description The chat ran in the hub's frame (true) or on its own (false). */
            framed?: boolean;
            /** @description The event, one of the vocabulary's (lib/insights.Vocabulary). */
            name: components["schemas"]["InsightsEventName"];
            /** @description How it ended, where the event has one. */
            result?: components["schemas"]["InsightsResult"];
            /** @description Which kind, one of the values the event allows. */
            variant?: string;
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
        GitRepo: {
            /** @description The branch checked out; missing for a detached HEAD. */
            branch?: string;
            /** @description The origin's host, such as github.com. */
            host?: string;
            /** @description The origin's owner and name (acme/api), without its URL's credentials. */
            name: string;
            /** @description Where it is on the machine; of several worktrees, the one last used. */
            path: string;
            /**
             * Format: date-time
             * @description When git last changed the checkout: a commit, a checkout, a staged file.
             */
            used_at?: string;
        };
        GitReposReport: {
            repos: components["schemas"]["GitRepo"][];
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
            insights: components["schemas"]["InsightsState"];
            instance: components["schemas"]["Instance"];
            instances: components["schemas"]["InstanceList"];
            limits: components["schemas"]["ChangedEvent"];
            logins: components["schemas"]["LoginsState"];
            removed: components["schemas"]["RemovedEvent"];
            tasks: components["schemas"]["TasksState"];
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
             * @description The longest name of a login token, in characters.
             * @constant
             */
            max_login_name: 60;
            /**
             * @description The most login tokens the hub keeps.
             * @constant
             */
            max_logins: 50;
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
        /**
         * InsightsAgent
         * @example claude
         * @enum {string}
         */
        InsightsAgent: "claude" | "codex" | "pi" | "agy" | "custom";
        InsightsBody: {
            /** @description The pages' events by device. */
            devices: components["schemas"]["InsightsSplit"];
            /** @description The hub takes insights. */
            enabled: boolean;
            /** @description The errors the pages showed and the calls that failed, most frequent first (at most 10). */
            errors: components["schemas"]["InsightsErrorRow"][];
            /** @description The pages' features by use, most used first. */
            features: components["schemas"]["InsightsFeature"][];
            /** @description The chat's events in the hub's frame (framed) or on its own (standalone). */
            framing: components["schemas"]["InsightsSplit"];
            /** @description What the instances saw of their agents: usage-limit stops, failed turns, errors, restarts, logins and failed updates. */
            friction: components["schemas"]["InsightsFriction"][];
            /** @description The first UTC day of the range, YYYY-MM-DD. */
            from: string;
            /** @description The dialogs opened in the range and how they ended, most opened first. */
            funnels: components["schemas"]["InsightsFunnel"][];
            /**
             * @description The range asked for.
             * @enum {string}
             */
            range: "7d" | "30d" | "90d";
            /** @description The last UTC day of the range. */
            to: string;
            /**
             * Format: int64
             * @description How many events the pages recorded in the range.
             */
            total: number;
            /** @description The pages' features nobody used in the range, from the vocabulary. */
            unused: components["schemas"]["InsightsUnused"][];
            /** @description How long approvals, questions and plans waited for an answer, by kind, then by the device that answered. */
            waits: components["schemas"]["InsightsWait"][];
        };
        /**
         * InsightsDevice
         * @example phone
         * @enum {string}
         */
        InsightsDevice: "phone" | "desktop";
        /**
         * InsightsErrorCode
         * @example network
         * @enum {string}
         */
        InsightsErrorCode: "network" | "refused" | "server" | "conflict" | "not_signed_in" | "too_large" | "busy" | "login" | "download" | "verify" | "install" | "restart" | "unsupported" | "other";
        InsightsErrorRow: {
            /** Format: int64 */
            count: number;
            error?: components["schemas"]["InsightsErrorCode"];
            name: string;
            surface: components["schemas"]["InsightsSurface"];
            variant?: string;
        };
        /**
         * InsightsEventName
         * @example composer.send
         * @enum {string}
         */
        InsightsEventName: "composer.send" | "composer.steer" | "composer.attach" | "file.open" | "file.tab_pin" | "file.tab_close" | "preview.open" | "changes.open" | "changes.draft" | "changes.commit" | "diff.note_add" | "terminal.open" | "terminal.paste" | "settings.change" | "sessions.resume" | "copy.markdown" | "usage.open" | "request.answer" | "hub.open_agent" | "hub.update" | "hub.agent_update" | "hub.dispatch_start" | "hub.filter" | "hub.group" | "hub.pin" | "hub.trends_range" | "hub.trends_by" | "hub.limits_expand" | "hub.card_fold" | "hub.push_enable" | "hub.settings_tab" | "hub.insights_range" | "hub.assign" | "hub.inbox_open" | "hub.inbox_answer" | "hub.tasks_open" | "hub.issues_open" | "hub.usage_open" | "hub.tasks_search" | "hub.task_open" | "hub.task_show" | "hub.task_review" | "hub.task_delete" | "dialog.open" | "dialog.end" | "error.shown" | "request.wait" | "agent.limit_stop" | "agent.turn_failed" | "agent.error" | "agent.restart" | "agent.login_required" | "instance.update" | "agent_cli.update";
        InsightsFeature: {
            /** Format: int64 */
            count: number;
            /** Format: int64 */
            desktop: number;
            name: string;
            /** Format: int64 */
            phone: number;
            surface: components["schemas"]["InsightsSurface"];
        };
        InsightsFriction: {
            /** Format: int64 */
            count: number;
            error?: components["schemas"]["InsightsErrorCode"];
            name: string;
            variant?: string;
        };
        InsightsFunnel: {
            /** Format: int64 */
            cancelled: number;
            dialog: string;
            /** Format: int64 */
            done: number;
            /** Format: int64 */
            failed: number;
            /** Format: int64 */
            opened: number;
        };
        InsightsPost: {
            /** @description The events since the page last sent, each one of the vocabulary's with only the properties it allows. */
            events: components["schemas"]["Event"][];
        };
        /**
         * InsightsResult
         * @example done
         * @enum {string}
         */
        InsightsResult: "done" | "cancel" | "error" | "approve" | "deny" | "answer";
        InsightsSplit: {
            /** Format: int64 */
            desktop?: number;
            /** Format: int64 */
            framed?: number;
            /** Format: int64 */
            phone?: number;
            /** Format: int64 */
            standalone?: number;
            /** Format: int64 */
            unknown: number;
        };
        InsightsState: {
            /** @description The hub takes insights; off, pages stop sending them. */
            enabled: boolean;
            /**
             * Format: date-time
             * @description When the hub sent the event.
             */
            time?: string;
        };
        /**
         * InsightsSurface
         * @example chat
         * @enum {string}
         */
        InsightsSurface: "chat" | "hub" | "instance";
        InsightsSwitch: {
            /** @description Take insights (the default), or not: off, the hub and its instances drop them, and pages stop sending. */
            enabled: boolean;
        };
        InsightsUnused: {
            name: string;
            surface: components["schemas"]["InsightsSurface"];
        };
        /** @description The insights' vocabulary (lib/insights.Vocabulary): each event's surfaces, results, variants, and whether it takes an error code or a duration. The page's generated types have it (insightsVocabulary). */
        InsightsVocabulary: Record<string, never>;
        InsightsWait: {
            /** Format: int64 */
            answer: number;
            /** Format: int64 */
            approve: number;
            /**
             * @description all, or the device of the chat that answered (unknown: another client, or one that didn't say).
             * @enum {string}
             */
            by: "all" | "phone" | "desktop" | "unknown";
            /**
             * Format: int64
             * @description Withdrawn or expired before an answer.
             */
            cancel: number;
            /** Format: int64 */
            count: number;
            /** Format: int64 */
            deny: number;
            /** @enum {string} */
            kind: "approval" | "question" | "plan";
            /** Format: int64 */
            p50_ms: number;
            /** Format: int64 */
            p90_ms: number;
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
        LoginChange: {
            /**
             * @description The agent it logs in; PUT can't change it.
             * @enum {string}
             */
            agent: "claude" | "codex";
            /** @description The last day the token works (YYYY-MM-DD); missing for unknown. */
            expires_on?: string;
            /** @description The machines that get it, which must have a key of their own. */
            machines: string[];
            name: string;
            /** @description The token, which no answer returns; with PUT, missing keeps the one the hub has. White space in it, as a terminal's line breaks, is dropped. */
            token?: string;
        };
        LoginExpiry: {
            /** @enum {string} */
            agent: "claude" | "codex";
            expires_on: string;
            id: string;
            name: string;
        };
        LoginMachine: {
            name: string;
            /**
             * Format: date-time
             * @description When a Tendyard on the machine last got the token, since the hub started; missing until one did.
             */
            taken_at?: string;
        };
        LoginView: {
            /**
             * @description The agent it logs in.
             * @enum {string}
             */
            agent: "claude" | "codex";
            /** @description The last day the token works (YYYY-MM-DD, UTC), as the user entered it; the hub gives it to no machine after that. */
            expires_on?: string;
            id: string;
            /** @description The machines that get it, by name. */
            machines: components["schemas"]["LoginMachine"][];
            /** @description What the user calls it, such as the account it is of. */
            name: string;
            /** Format: date-time */
            updated_at: string;
        };
        LoginsBody: {
            logins: components["schemas"]["LoginView"][];
        };
        LoginsState: {
            expiring: components["schemas"]["LoginExpiry"][];
        };
        MachineStatus: {
            can_get_key?: boolean;
            fingerprint?: string;
            /** Format: date-time */
            issued_at?: string;
            /** Format: date-time */
            last_used?: string;
            name: string;
            own_key_blocked?: string;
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
        OrgReport: {
            /** @description The collector's address. */
            address?: string;
            enabled: boolean;
            /** @description Why the last report failed; the hub tries again every half hour. */
            error?: string;
            organization?: string;
            /** @description What the organization calls this hub's person. */
            person?: string;
            /** Format: date-time */
            sent_at?: string;
            /** @description The last UTC day it reported; missing before the first. */
            sent_through?: string;
            /** @description The first UTC day it reports, the one it was turned on. */
            since?: string;
        };
        OrgReportLink: {
            /** @description <collector>/join#<key> */
            link: string;
        };
        OrgReportOffer: {
            address: string;
            /** @description Yesterday as the hub would report it. It isn't: reporting starts with the day it is turned on. */
            example: components["schemas"]["OrgStatsDay"];
            organization: string;
            person: string;
        };
        OrgStatsDay: {
            /** @description The UTC day, YYYY-MM-DD. */
            day: string;
            /** @description What the hub's insights counted. */
            features: components["schemas"]["OrgStatsFeature"][];
            /** @description The tasks that ended, by agent type. */
            tasks: components["schemas"]["OrgStatsTasks"][];
            /** @description The agents' spend, by agent type and model. */
            usage: components["schemas"]["OrgStatsUsage"][];
            /** @description How long the agents worked, by agent type. */
            work: components["schemas"]["OrgStatsWork"][];
        };
        OrgStatsFeature: {
            agent?: components["schemas"]["InsightsAgent"];
            /** Format: int64 */
            count: number;
            device?: components["schemas"]["InsightsDevice"];
            error?: components["schemas"]["InsightsErrorCode"];
            name: components["schemas"]["InsightsEventName"];
            result?: components["schemas"]["InsightsResult"];
            surface: components["schemas"]["InsightsSurface"];
            variant?: string;
        };
        OrgStatsTasks: {
            agent: components["schemas"]["InsightsAgent"];
            /** Format: int64 */
            completed: number;
            /** Format: int64 */
            failed: number;
            /**
             * Format: int64
             * @description Of them all, those handed out from the hub's page.
             */
            handed_out: number;
            /**
             * Format: int64
             * @description Stopped by a usage limit.
             */
            limited: number;
        };
        OrgStatsUsage: {
            agent: components["schemas"]["InsightsAgent"];
            /** Format: int64 */
            cache_read: number;
            /** Format: int64 */
            cache_write: number;
            /** Format: int64 */
            input: number;
            /** @description The model, when it is one of the agents' makers'; other for any other, whose name may say something of yours; empty when unknown. */
            model: string;
            /** Format: int64 */
            output: number;
            /**
             * Format: double
             * @description API-equivalent cost in USD, at list prices.
             */
            usd: number;
        };
        OrgStatsWork: {
            agent: components["schemas"]["InsightsAgent"];
            /** Format: int64 */
            seconds: number;
        };
        OwnKeyBody: {
            fingerprint: string;
            machine: string;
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
        Repo: {
            /** @description The branch checked out; missing for a detached HEAD. */
            branch?: string;
            /** @description The origin's host, such as github.com. */
            host?: string;
            /** @description The IDs of the instances that have it. */
            instances: string[];
            machine?: string;
            /** @description The origin's owner and name (acme/api), without its URL's credentials. */
            name: string;
            /** @description Where it is on the machine; of several worktrees, the one last used. */
            path: string;
            /**
             * Format: date-time
             * @description When git last changed the checkout: a commit, a checkout, a staged file.
             */
            used_at?: string;
        };
        ReposBody: {
            /** @description The last used first. */
            repos: components["schemas"]["Repo"][];
        };
        RevokeSessionsBody: {
            authenticated: boolean;
            /**
             * Format: int64
             * @description How many push devices whose sessions ended the hub stopped pushing to.
             */
            ended_devices: number;
        };
        Row: {
            agent?: components["schemas"]["InsightsAgent"];
            /** @description How many durations fell in each bucket (lib/insights.BucketBounds), when the event has one. */
            buckets?: number[] | null;
            /** Format: int64 */
            count: number;
            /** @description The UTC day, YYYY-MM-DD. */
            day: string;
            device?: components["schemas"]["InsightsDevice"];
            error?: components["schemas"]["InsightsErrorCode"];
            /**
             * @description framed in the hub, standalone, or missing when unknown.
             * @enum {string}
             */
            framed?: "framed" | "standalone";
            name: components["schemas"]["InsightsEventName"];
            result?: components["schemas"]["InsightsResult"];
            /**
             * Format: int64
             * @description The durations' sum, in milliseconds.
             */
            sum_ms?: number;
            surface: components["schemas"]["InsightsSurface"];
            variant?: string;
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
        SimilarBody: {
            /** @description The task most like the text of each instance that had one, the most like it first. */
            tasks: components["schemas"]["SimilarTask"][];
        };
        SimilarTask: {
            id: string;
            /** @description The instance that worked on it. */
            instance: string;
            /** @description The start of what was asked. */
            prompt: string;
            /**
             * Format: double
             * @description How much of the text it has, from 0 to 1; a quarter more for a task the user accepted.
             */
            score: number;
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
        StatsBody: {
            /**
             * Format: int64
             * @description How many people were active in the range.
             */
            active: number;
            agents: components["schemas"]["StatsSplit"][];
            /** Format: int64 */
            completed: number;
            /** @description Each day of the range. */
            days: components["schemas"]["StatsDay"][];
            /** Format: int64 */
            failed: number;
            /** @description The pages' features, those most people use first. */
            features: components["schemas"]["StatsFeature"][];
            /** @description The first UTC day, YYYY-MM-DD. */
            from: string;
            /** Format: int64 */
            handed_out: number;
            /**
             * Format: int64
             * @description How long the collector keeps a day.
             */
            keep_days: number;
            /** Format: int64 */
            limited: number;
            models: components["schemas"]["StatsSplit"][];
            organization: string;
            /** @description Everyone who may report, by name. */
            people: components["schemas"]["StatsPerson"][];
            /** @enum {string} */
            range: "7d" | "30d" | "90d";
            /** @description The last. */
            to: string;
            /**
             * Format: int64
             * @description The tokens of every kind.
             */
            tokens: number;
            /** @description The pages' features nobody used in the range. */
            unused: components["schemas"]["StatsFeature"][];
            /**
             * Format: double
             * @description API-equivalent cost in USD, at list prices.
             */
            usd: number;
            /** Format: int64 */
            work_seconds: number;
        };
        StatsDay: {
            /**
             * Format: int64
             * @description How many people were active.
             */
            active: number;
            /** Format: int64 */
            completed: number;
            day: string;
            /** Format: int64 */
            failed: number;
            /** Format: int64 */
            handed_out: number;
            /** Format: int64 */
            limited: number;
            /**
             * Format: int64
             * @description The tokens of every kind.
             */
            tokens: number;
            /**
             * Format: double
             * @description API-equivalent cost in USD, at list prices.
             */
            usd: number;
            /** Format: int64 */
            work_seconds: number;
        };
        StatsFeature: {
            /** Format: int64 */
            count: number;
            name: string;
            /**
             * Format: int64
             * @description How many people used it.
             */
            people: number;
            surface: components["schemas"]["InsightsSurface"];
        };
        StatsPerson: {
            /**
             * Format: int64
             * @description The days an agent of theirs worked or a page was used.
             */
            active_days: number;
            agents: components["schemas"]["StatsSplit"][];
            /** Format: int64 */
            completed: number;
            /** Format: date-time */
            created_at: string;
            /** Format: int64 */
            desktop: number;
            /** Format: int64 */
            failed: number;
            /** @description What they used, the most used first. */
            features: components["schemas"]["StatsFeature"][];
            /** Format: int64 */
            handed_out: number;
            id: string;
            /** Format: int64 */
            limited: number;
            models: components["schemas"]["StatsSplit"][];
            name: string;
            /**
             * Format: int64
             * @description What they did on a phone's pages.
             */
            phone: number;
            /**
             * Format: date-time
             * @description When their hub last reported; missing for never, or since they erased their reports.
             */
            reported_at?: string;
            /**
             * Format: int64
             * @description The tokens of every kind.
             */
            tokens: number;
            /**
             * Format: double
             * @description API-equivalent cost in USD, at list prices.
             */
            usd: number;
            /** Format: int64 */
            work_seconds: number;
        };
        StatsPersonChange: {
            /** @description What the figures call the person; they see it before they turn reporting on. */
            name: string;
        };
        StatsPersonKey: {
            id: string;
            /** @description Goes in the person's link, <collector>/join#<key>. The collector keeps only its hash. */
            key: string;
            name: string;
        };
        StatsSession: {
            authenticated: boolean;
        };
        StatsSignIn: {
            token: string;
        };
        StatsSplit: {
            /** Format: int64 */
            completed: number;
            /** Format: int64 */
            failed: number;
            /** Format: int64 */
            handed_out: number;
            key: string;
            /** Format: int64 */
            limited: number;
            /**
             * Format: int64
             * @description How many people it is of.
             */
            people: number;
            /**
             * Format: int64
             * @description The tokens of every kind.
             */
            tokens: number;
            /**
             * Format: double
             * @description API-equivalent cost in USD, at list prices.
             */
            usd: number;
            /** Format: int64 */
            work_seconds: number;
        };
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
        TaskCard: {
            cost?: components["schemas"]["TaskCost"];
            /** Format: date-time */
            ended_at?: string;
            errors?: string[] | null;
            /** Format: int64 */
            id: number;
            prompt: string;
            reply?: string;
            reply_cut?: boolean;
            session_id?: string;
            session_name?: string;
            /** Format: date-time */
            started_at: string;
            status: components["schemas"]["TaskStatus"];
        };
        TaskCost: {
            /**
             * Format: int64
             * @description The model calls counted.
             */
            calls: number;
            tokens: components["schemas"]["Tokens"];
            /**
             * Format: double
             * @description The API-equivalent cost at list prices.
             */
            usd: number;
        };
        TaskDetail: {
            agent?: string;
            cost?: components["schemas"]["TaskCost"];
            /**
             * Format: date-time
             * @description When the user deleted the card: nothing else of it is left.
             */
            deleted_at?: string;
            /** @description The agent's working directory. */
            directory?: string;
            /** @description The instance's cards under this one, its newest; only with stacked=true, and missing when there are none. */
            earlier?: components["schemas"]["TaskEarlier"];
            /** Format: date-time */
            ended_at?: string;
            /** @description The errors the agent reported. */
            errors?: string[] | null;
            /** @description What happened to the card, the earliest first. */
            events: components["schemas"]["TaskEvent"][];
            /** @description The start of the reply, or the part of it that has the search's word. */
            excerpt?: string;
            /** @description The task was running when its instance stopped, was forgotten or runs anew: its end is unknown. Of a queued one: the agent doesn't have it (any more), neither in its queue nor started. */
            gone?: boolean;
            /**
             * Format: date-time
             * @description When the user handed it out from the hub's page; missing for one asked in the agent's own chat.
             */
            handed_at?: string;
            /** @description The card's ID, from the instance, the task's start and its message: a task sent again is the same card. */
            id: string;
            /** @description The ID of the instance that worked on it; it may be gone. */
            instance?: string;
            instance_name?: string;
            machine?: string;
            /**
             * Format: int64
             * @description The message that started the task, in the instance's conversation; the first is 0.
             */
            message_id: number;
            /** @description The start of the user's message. */
            prompt: string;
            /** @description The ID of the card this one does again. */
            redo_of?: string;
            /** @description The agent's last message of the task, up to 64 KiB. */
            reply?: string;
            /** @description The reply was longer. */
            reply_cut?: boolean;
            /** @description What the user thought of it. */
            review?: components["schemas"]["TaskReview"];
            /** @description The card and those that do it again, the first round first; missing for one done once. */
            rounds?: components["schemas"]["TaskRound"][] | null;
            /**
             * @description Whose task it is: personal, the hub's user's.
             * @enum {string}
             */
            scope: "personal";
            /** @description The agent's session the task is in. */
            session_id?: string;
            session_name?: string;
            /** Format: date-time */
            started_at: string;
            /**
             * @description As the instance said it last; queued, one the user handed out that its agent hasn't started; missing for a deleted card.
             * @enum {string}
             */
            status?: "queued" | "running" | "completed" | "failed" | "limited";
        };
        TaskEarlier: {
            /** Format: int64 */
            count: number;
            /**
             * Format: int64
             * @description Those that failed or stopped at a usage limit, and have no review.
             */
            failed?: number;
            /**
             * Format: int64
             * @description Those the user handed out that completed, neither accepted nor abandoned yet.
             */
            to_review?: number;
        };
        TaskEvent: {
            /** @enum {string} */
            action: "sent" | "started" | "completed" | "failed" | "limited" | "reviewed" | "deleted";
            /** @description The instance's ID, or owner, the hub's user. */
            actor: string;
            /** Format: date-time */
            at: string;
        };
        TaskHandOut: {
            /** @description The ID of the instance it goes to. */
            instance: string;
            /** @description The message, as it is sent. */
            prompt: string;
            /** @description The ID of the card it does again. */
            redo_of?: string;
        };
        TaskReview: {
            /** Format: date-time */
            at: string;
            note?: string;
            /** @enum {string} */
            verdict: "accepted" | "redo" | "abandoned";
        };
        TaskReviewBody: {
            note?: string;
            /**
             * @description Empty takes the review back.
             * @enum {string}
             */
            verdict: "accepted" | "redo" | "abandoned" | "";
        };
        TaskRound: {
            /** @description As the card's. */
            gone?: boolean;
            id: string;
            /** @description The start of what was asked in this round. */
            prompt: string;
            review?: components["schemas"]["TaskReview"];
            /** Format: date-time */
            started_at: string;
            /** @enum {string} */
            status: "queued" | "running" | "completed" | "failed" | "limited";
            /**
             * Format: double
             * @description What the round cost, at list prices.
             */
            usd?: number;
        };
        /**
         * TaskStatus
         * @example running
         * @enum {string}
         */
        TaskStatus: "running" | "completed" | "failed" | "limited";
        TaskSummary: {
            agent?: string;
            cost?: components["schemas"]["TaskCost"];
            /**
             * Format: date-time
             * @description When the user deleted the card: nothing else of it is left.
             */
            deleted_at?: string;
            /** @description The agent's working directory. */
            directory?: string;
            /** @description The instance's cards under this one, its newest; only with stacked=true, and missing when there are none. */
            earlier?: components["schemas"]["TaskEarlier"];
            /** Format: date-time */
            ended_at?: string;
            /** @description The errors the agent reported. */
            errors?: string[] | null;
            /** @description The start of the reply, or the part of it that has the search's word. */
            excerpt?: string;
            /** @description The task was running when its instance stopped, was forgotten or runs anew: its end is unknown. Of a queued one: the agent doesn't have it (any more), neither in its queue nor started. */
            gone?: boolean;
            /**
             * Format: date-time
             * @description When the user handed it out from the hub's page; missing for one asked in the agent's own chat.
             */
            handed_at?: string;
            /** @description The card's ID, from the instance, the task's start and its message: a task sent again is the same card. */
            id: string;
            /** @description The ID of the instance that worked on it; it may be gone. */
            instance?: string;
            instance_name?: string;
            machine?: string;
            /**
             * Format: int64
             * @description The message that started the task, in the instance's conversation; the first is 0.
             */
            message_id: number;
            /** @description The start of the user's message. */
            prompt: string;
            /** @description The ID of the card this one does again. */
            redo_of?: string;
            /** @description What the user thought of it. */
            review?: components["schemas"]["TaskReview"];
            /** @description The card and those that do it again, the first round first; missing for one done once. */
            rounds?: components["schemas"]["TaskRound"][] | null;
            /**
             * @description Whose task it is: personal, the hub's user's.
             * @enum {string}
             */
            scope: "personal";
            /** @description The agent's session the task is in. */
            session_id?: string;
            session_name?: string;
            /** Format: date-time */
            started_at: string;
            /**
             * @description As the instance said it last; queued, one the user handed out that its agent hasn't started; missing for a deleted card.
             * @enum {string}
             */
            status?: "queued" | "running" | "completed" | "failed" | "limited";
        };
        TasksBatch: {
            tasks: components["schemas"]["TaskCard"][] | null;
        };
        TasksBody: {
            /** @description Agents on the joined machines may look the cards up (agentapi mcp). */
            agents?: boolean;
            /** @description The hub keeps new cards. */
            enabled: boolean;
            /** @description There are more after these (offset). */
            has_more: boolean;
            /** @description The latest started first. */
            tasks: components["schemas"]["TaskSummary"][];
        };
        TasksDay: {
            /** Format: int64 */
            completed: number;
            /** @description The day, as YYYY-MM-DD in the time zone asked for. */
            date: string;
            /** Format: int64 */
            failed: number;
            /**
             * Format: int64
             * @description Those a usage limit stopped.
             */
            limited: number;
            /**
             * Format: int64
             * @description How long they took, added up.
             */
            seconds: number;
            /**
             * Format: double
             * @description What they cost, at list prices.
             */
            usd: number;
        };
        TasksOverview: {
            /** @description The last 7 days, the earliest first and today last. */
            days: components["schemas"]["TasksDay"][];
            /**
             * Format: int64
             * @description The tasks an agent works on now.
             */
            running: number;
            /**
             * Format: int64
             * @description Those the user handed out and neither accepted nor abandoned yet: what handed=open lists.
             */
            to_review: number;
        };
        TasksState: {
            /** @description Agents on the joined machines may look the cards up. */
            agents?: boolean;
            /** @description The hub keeps new cards. */
            enabled: boolean;
            /**
             * Format: date-time
             * @description When the hub sent it.
             */
            time: string;
        };
        TasksSwitch: {
            /** @description Let the agents on every joined machine look up the cards and the agents through agentapi mcp; off by default. Missing leaves it as it is. */
            agents?: boolean;
            /** @description Keep task cards (the default), or not: off, the hub keeps no new ones and its instances stop sending them; the ones it has stay. Missing leaves it as it is. */
            enabled?: boolean;
        };
        Tokens: {
            /**
             * Format: int64
             * @description Input tokens read from the prompt cache.
             */
            cache_read: number;
            /**
             * Format: int64
             * @description Input tokens written to the prompt cache.
             */
            cache_write: number;
            /**
             * Format: int64
             * @description Input tokens written to Anthropic's one-hour prompt cache.
             */
            cache_write_1h?: number;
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
  max_login_name: 60,
  max_logins: 50,
  max_providers: 50,
  min_instance_version: "5.20.0",
} as const satisfies components["schemas"]["HubLimits"];

// insightsVocabulary is InsightsVocabulary's x-vocabulary: each insights
// event's surfaces, results and variants, and whether it takes an error
// code or a duration (lib/insights.Vocabulary).
export const insightsVocabulary = {
  "agent.error": {"surfaces":["instance"],"results":[],"variants":["error","warning"],"errors":false,"duration":false},
  "agent.limit_stop": {"surfaces":["instance"],"results":[],"variants":[],"errors":false,"duration":false},
  "agent.login_required": {"surfaces":["instance"],"results":[],"variants":[],"errors":false,"duration":false},
  "agent.restart": {"surfaces":["instance"],"results":[],"variants":["restarting","exited","failed"],"errors":false,"duration":false},
  "agent.turn_failed": {"surfaces":["instance"],"results":[],"variants":[],"errors":false,"duration":false},
  "agent_cli.update": {"surfaces":["instance"],"results":["done","error"],"variants":[],"errors":true,"duration":false},
  "changes.commit": {"surfaces":["chat"],"results":[],"variants":["commit","pr"],"errors":false,"duration":false},
  "changes.draft": {"surfaces":["chat"],"results":["done","error"],"variants":["commit","pr"],"errors":true,"duration":false},
  "changes.open": {"surfaces":["chat"],"results":[],"variants":[],"errors":false,"duration":false},
  "composer.attach": {"surfaces":["chat"],"results":["done","error"],"variants":["image","file"],"errors":true,"duration":false},
  "composer.send": {"surfaces":["chat"],"results":["done","error"],"variants":["direct","queued"],"errors":true,"duration":false},
  "composer.steer": {"surfaces":["chat"],"results":["done","error"],"variants":[],"errors":true,"duration":false},
  "copy.markdown": {"surfaces":["chat"],"results":[],"variants":[],"errors":false,"duration":false},
  "dialog.end": {"surfaces":["chat","hub"],"results":["done","cancel","error"],"variants":["add_account","join_hub","webhook","earlier_sessions","terminal_paste","hub_add_instance","hub_dispatch","hub_settings","hub_wrapped","hub_agent_update","hub_update"],"errors":true,"duration":false},
  "dialog.open": {"surfaces":["chat","hub"],"results":[],"variants":["add_account","join_hub","webhook","earlier_sessions","terminal_paste","hub_add_instance","hub_dispatch","hub_settings","hub_wrapped","hub_agent_update","hub_update"],"errors":false,"duration":false},
  "diff.note_add": {"surfaces":["chat"],"results":[],"variants":[],"errors":false,"duration":false},
  "error.shown": {"surfaces":["chat","hub"],"results":[],"variants":["toast","banner"],"errors":true,"duration":false},
  "file.open": {"surfaces":["chat"],"results":[],"variants":["text","markdown","image","pdf","html","diff","other"],"errors":false,"duration":false},
  "file.tab_close": {"surfaces":["chat"],"results":[],"variants":[],"errors":false,"duration":false},
  "file.tab_pin": {"surfaces":["chat"],"results":[],"variants":[],"errors":false,"duration":false},
  "hub.agent_update": {"surfaces":["hub"],"results":["done","error"],"variants":[],"errors":true,"duration":false},
  "hub.assign": {"surfaces":["hub"],"results":["done","error"],"variants":["same","new"],"errors":true,"duration":false},
  "hub.card_fold": {"surfaces":["hub"],"results":[],"variants":["fold","unfold"],"errors":false,"duration":false},
  "hub.dispatch_start": {"surfaces":["hub"],"results":["done","error"],"variants":[],"errors":true,"duration":false},
  "hub.filter": {"surfaces":["hub"],"results":[],"variants":["all","needs-you","working","unread","offline","agent"],"errors":false,"duration":false},
  "hub.group": {"surfaces":["hub"],"results":[],"variants":["set","clear"],"errors":false,"duration":false},
  "hub.inbox_answer": {"surfaces":["hub"],"results":["done","error"],"variants":["approval","question","plan"],"errors":true,"duration":false},
  "hub.inbox_open": {"surfaces":["hub"],"results":[],"variants":[],"errors":false,"duration":false},
  "hub.insights_range": {"surfaces":["hub"],"results":[],"variants":["7d","30d","90d"],"errors":false,"duration":false},
  "hub.issues_open": {"surfaces":["hub"],"results":[],"variants":[],"errors":false,"duration":false},
  "hub.limits_expand": {"surfaces":["hub"],"results":[],"variants":[],"errors":false,"duration":false},
  "hub.open_agent": {"surfaces":["hub"],"results":[],"variants":[],"errors":false,"duration":false},
  "hub.pin": {"surfaces":["hub"],"results":[],"variants":["pin","unpin"],"errors":false,"duration":false},
  "hub.push_enable": {"surfaces":["hub"],"results":["done","cancel","error"],"variants":[],"errors":true,"duration":false},
  "hub.settings_tab": {"surfaces":["hub"],"results":[],"variants":["favorites","providers","github","machines","devices","insights","tasks","accounts","organization"],"errors":false,"duration":false},
  "hub.task_delete": {"surfaces":["hub"],"results":["done","error"],"variants":[],"errors":true,"duration":false},
  "hub.task_open": {"surfaces":["hub"],"results":[],"variants":[],"errors":false,"duration":false},
  "hub.task_review": {"surfaces":["hub"],"results":["done","error"],"variants":["accepted","redo","abandoned","clear"],"errors":true,"duration":false},
  "hub.task_show": {"surfaces":["hub"],"results":[],"variants":[],"errors":false,"duration":false},
  "hub.tasks_open": {"surfaces":["hub"],"results":[],"variants":[],"errors":false,"duration":false},
  "hub.tasks_search": {"surfaces":["hub"],"results":[],"variants":["text","status","handed"],"errors":false,"duration":false},
  "hub.trends_by": {"surfaces":["hub"],"results":[],"variants":["agent","machine","provider","model","group"],"errors":false,"duration":false},
  "hub.trends_range": {"surfaces":["hub"],"results":[],"variants":["7d","30d","90d","month","year"],"errors":false,"duration":false},
  "hub.update": {"surfaces":["hub"],"results":["done","error"],"variants":["one","all"],"errors":true,"duration":false},
  "hub.usage_open": {"surfaces":["hub"],"results":[],"variants":[],"errors":false,"duration":false},
  "instance.update": {"surfaces":["instance"],"results":["done","error"],"variants":[],"errors":true,"duration":false},
  "preview.open": {"surfaces":["chat"],"results":[],"variants":["pdf","html","mermaid"],"errors":false,"duration":false},
  "request.answer": {"surfaces":["chat"],"results":["approve","deny","answer","error"],"variants":["approval","question","plan"],"errors":true,"duration":false},
  "request.wait": {"surfaces":["instance"],"results":["approve","deny","answer","cancel"],"variants":["approval","question","plan"],"errors":false,"duration":true},
  "sessions.resume": {"surfaces":["chat"],"results":["done","error"],"variants":["resume","fork"],"errors":true,"duration":false},
  "settings.change": {"surfaces":["chat"],"results":["done","error"],"variants":["model","effort","permission_mode","provider","account"],"errors":true,"duration":false},
  "terminal.open": {"surfaces":["chat"],"results":[],"variants":[],"errors":false,"duration":false},
  "terminal.paste": {"surfaces":["chat"],"results":[],"variants":["key","dialog"],"errors":false,"duration":false},
  "usage.open": {"surfaces":["chat"],"results":[],"variants":[],"errors":false,"duration":false},
} as const;
