-- The quality a title is asked for in, and built-in profiles that are the
-- resolution they name (ADR-0084).
--
-- quality_profile_id: the profile chosen with a request, given to the title
-- when the request is approved. NULL is the instance's default, and is every
-- request made before this; a deleted profile goes back to it, as a title's
-- does (migration 0021).
ALTER TABLE media_request ADD COLUMN quality_profile_id INTEGER
    REFERENCES quality_profile(id) ON DELETE SET NULL;

-- The most seeded accepted release is now the one fetched (ADR-0082), so a
-- profile that also allows a lower resolution mostly fetches that. Only a
-- built-in profile still exactly as it shipped is narrowed.
UPDATE quality_profile
   SET allowed = '["HDTV-1080p","WEBRip-1080p","WEBDL-1080p","Bluray-1080p"]'
 WHERE builtin = 1 AND name = 'HD-1080p'
   AND allowed = '["HDTV-720p","WEBRip-720p","WEBDL-720p","Bluray-720p","HDTV-1080p","WEBRip-1080p","WEBDL-1080p","Bluray-1080p"]';

UPDATE quality_profile
   SET allowed = '["WEBRip-2160p","WEBDL-2160p","Bluray-2160p","Remux-2160p"]'
 WHERE builtin = 1 AND name = 'Ultra-HD'
   AND allowed = '["WEBDL-1080p","Bluray-1080p","Remux-1080p","WEBRip-2160p","WEBDL-2160p","Bluray-2160p","Remux-2160p"]';
