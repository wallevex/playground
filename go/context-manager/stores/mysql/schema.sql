CREATE TABLE IF NOT EXISTS cm_sessions (
 session_id VARBINARY(191) NOT NULL PRIMARY KEY,
 last_seq BIGINT NOT NULL DEFAULT 0
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE TABLE IF NOT EXISTS cm_turns (
 session_id VARBINARY(191) NOT NULL,
 turn_id VARBINARY(191) NOT NULL,
 first_seq BIGINT NOT NULL,
 last_seq BIGINT NOT NULL,
 PRIMARY KEY(session_id,turn_id),
 UNIQUE KEY cm_turn_end(session_id,last_seq)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE TABLE IF NOT EXISTS cm_messages (
 session_id VARBINARY(191) NOT NULL,
 seq BIGINT NOT NULL,
 message_id VARBINARY(191) NOT NULL,
 turn_id VARBINARY(191) NOT NULL,
 payload JSON NOT NULL,
 PRIMARY KEY(session_id,seq),
 UNIQUE KEY cm_message_id(session_id,message_id),
 KEY cm_message_turn(session_id,turn_id,seq)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE TABLE IF NOT EXISTS cm_summaries (
 session_id VARBINARY(191) NOT NULL PRIMARY KEY,
 revision BIGINT NOT NULL,
 covered_seq BIGINT NOT NULL,
 covered_id VARBINARY(191) NOT NULL,
 summary_text MEDIUMTEXT NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
