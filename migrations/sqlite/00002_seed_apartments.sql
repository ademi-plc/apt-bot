-- +goose Up
INSERT INTO apartments (id, name, address, check_in_instructions, lockbox_code, wifi_ssid, wifi_password, house_rules)
VALUES
    (1, 'Квартира 1', 'Тестовый адрес 1', 'Тестовая инструкция', 'TEST-CODE', 'TEST-WIFI', 'TEST-PASSWORD', 'Тестовые правила'),
    (2, 'Квартира 2', 'Тестовый адрес 2', 'Тестовая инструкция', 'TEST-CODE', 'TEST-WIFI', 'TEST-PASSWORD', 'Тестовые правила'),
    (3, 'Квартира 3', 'Тестовый адрес 3', 'Тестовая инструкция', 'TEST-CODE', 'TEST-WIFI', 'TEST-PASSWORD', 'Тестовые правила'),
    (4, 'Квартира 4', 'Тестовый адрес 4', 'Тестовая инструкция', 'TEST-CODE', 'TEST-WIFI', 'TEST-PASSWORD', 'Тестовые правила'),
    (5, 'Квартира 5', 'Тестовый адрес 5', 'Тестовая инструкция', 'TEST-CODE', 'TEST-WIFI', 'TEST-PASSWORD', 'Тестовые правила');

-- +goose Down
DELETE FROM apartments WHERE id IN (1, 2, 3, 4, 5);
