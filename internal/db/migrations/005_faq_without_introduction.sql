-- Keep published questions and answers, removing the obsolete section header.
UPDATE settings
SET value = CASE WHEN strpos(lower(value), '<b>') > 0
  THEN btrim(substr(value, strpos(lower(value), '<b>')))
  ELSE '' END
WHERE key = 'faq_text';
