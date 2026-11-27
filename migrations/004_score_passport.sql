-- Паспорт партитуры: авторы, распознанные по шапке при загрузке и правимые вручную
ALTER TABLE score ADD COLUMN composer text;
ALTER TABLE score ADD COLUMN lyricist text;
ALTER TABLE score ADD COLUMN tempo text;
