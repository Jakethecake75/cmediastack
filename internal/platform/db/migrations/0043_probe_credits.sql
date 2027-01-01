-- Where the end credits begin, from the file's own chapters (ADR-0089).
--
-- credits_ms: 0 when no chapter says; NULL for a probe taken before chapters
-- were read, which is taken again the next time the file is opened.
ALTER TABLE media_probe ADD COLUMN credits_ms INTEGER;
