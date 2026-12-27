-- Version 33: image_focus, the point of a backdrop that stays in view when a
-- screen shows only part of it (fractions of width and height), per image
-- key: the middle of its main faces. x and y are NULL for a backdrop
-- without a face (looked at; the clients crop it as before). A key without
-- a row has not been looked at yet.
CREATE TABLE image_focus (
    key TEXT PRIMARY KEY,
    x   REAL,
    y   REAL
);
