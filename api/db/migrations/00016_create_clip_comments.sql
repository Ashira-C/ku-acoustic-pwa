-- +goose Up
-- Comments under a practice clip, oldest first. One flat list, no replies.
CREATE TABLE clip_comments (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    -- Deleting a clip (or its song) removes its comments.
    clip_id    uuid        NOT NULL REFERENCES practice_clips (id) ON DELETE CASCADE,
    -- RESTRICT: members are never deleted, so comments of people who left the
    -- club keep their author.
    author_id  uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    content    text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    -- NULL until the author changes the text; the app then shows "edited".
    edited_at  timestamptz,

    CONSTRAINT clip_comments_content_check CHECK (char_length(content) BETWEEN 1 AND 1000)
);

-- "Comments of a clip in order" and the comment count of each clip.
CREATE INDEX clip_comments_clip_created_idx ON clip_comments (clip_id, created_at);

-- +goose Down
DROP TABLE clip_comments;
