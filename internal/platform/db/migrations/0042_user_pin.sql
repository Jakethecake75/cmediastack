-- A PIN that guards choosing a person on a shared device (ADR-0087).
--
-- pin_hash: argon2id, as a password is; NULL is no PIN.
-- pin_failures: wrong PINs in a row; the fifth ends the held session the
-- guesses were made against, and the count starts again.
ALTER TABLE app_user ADD COLUMN pin_hash TEXT;
ALTER TABLE app_user ADD COLUMN pin_failures INTEGER NOT NULL DEFAULT 0;
