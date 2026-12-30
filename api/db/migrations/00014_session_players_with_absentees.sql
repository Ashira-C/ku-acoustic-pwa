-- +goose Up
-- Keep every player of a session, not only the ones booked, so the
-- schedule can show who cannot come (decided 2026-12-26). Worked out at
-- generation time: the song's players may change later, and the schedule
-- is not rewritten (Phase 0).
ALTER TABLE rehearsal_session_attendees RENAME TO rehearsal_session_players;
ALTER INDEX rehearsal_session_attendees_pkey RENAME TO rehearsal_session_players_pkey;
ALTER INDEX rehearsal_session_attendees_user_idx RENAME TO rehearsal_session_players_user_idx;

-- Rows written so far are all attendees.
ALTER TABLE rehearsal_session_players ADD COLUMN attending boolean NOT NULL DEFAULT true;
ALTER TABLE rehearsal_session_players ALTER COLUMN attending DROP DEFAULT;

-- +goose Down
DELETE FROM rehearsal_session_players WHERE NOT attending;
ALTER TABLE rehearsal_session_players DROP COLUMN attending;
ALTER INDEX rehearsal_session_players_user_idx RENAME TO rehearsal_session_attendees_user_idx;
ALTER INDEX rehearsal_session_players_pkey RENAME TO rehearsal_session_attendees_pkey;
ALTER TABLE rehearsal_session_players RENAME TO rehearsal_session_attendees;
