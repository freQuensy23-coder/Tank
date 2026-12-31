-- Tank, PostgreSQL 16: a date of a story can also wait for a price.
--
-- How to run: as the baseline, in one transaction and as the owner role, never as "tank".
--
-- A date with token_id and move_percent comes back when the price of the token has moved by that many per cent since
-- created_at, down for a negative number, and at due_at at the latest. This migration only adds two columns that may be
-- empty. The previous release runs on the result: it reads the columns of a date by name, and such a date is to it a
-- plain date that comes at due_at.

DO $$ BEGIN
  IF current_user = 'tank' THEN
    RAISE EXCEPTION 'run a migration as the owner role, not as "tank"';
  END IF;
END $$;

ALTER TABLE tank.milestones ADD COLUMN token_id text;
ALTER TABLE tank.milestones ADD COLUMN move_percent double precision;
ALTER TABLE tank.milestones ADD CONSTRAINT milestones_price_check CHECK ((token_id IS NULL) = (move_percent IS NULL));
COMMENT ON COLUMN tank.milestones.token_id IS 'The token whose price can bring the story back before due_at. NULL: a plain date.';
COMMENT ON COLUMN tank.milestones.move_percent IS 'The move since created_at that brings the story back, in per cent; negative for a fall.';
