-- Whether the agent was asked for a report, and the result that it gave.
ALTER TABLE hub_runs ADD COLUMN reported INTEGER NOT NULL DEFAULT 0 CHECK (reported IN (0, 1));
ALTER TABLE hub_runs ADD COLUMN result TEXT NOT NULL DEFAULT '' CHECK (result IN ('', 'good', 'bad', 'neutral'));
ALTER TABLE hub_runs ADD COLUMN result_text TEXT NOT NULL DEFAULT '';
ALTER TABLE routine_runs ADD COLUMN reported INTEGER NOT NULL DEFAULT 0 CHECK (reported IN (0, 1));
ALTER TABLE routine_runs ADD COLUMN result TEXT NOT NULL DEFAULT '' CHECK (result IN ('', 'good', 'bad', 'neutral'));
ALTER TABLE routine_runs ADD COLUMN result_text TEXT NOT NULL DEFAULT '';
