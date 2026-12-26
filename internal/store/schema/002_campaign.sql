-- The utm_campaign of the link that brought a visit, on its first page view.
ALTER TABLE events ADD COLUMN campaign TEXT NOT NULL DEFAULT '';
