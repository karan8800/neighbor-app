-- Every shop gets a NeighborDoor code, written on a board outside the shop and on the riders' bags:
-- a shop-type code (G grocery, C chemist, AP apparel…; the list lives in server/internal/app/shop_types.go)
-- and a number that is unique across all shops and never changes, e.g. G-1001.
--   * shop_type: chosen by the seller; existing shops get the type that matches their category.
--   * shop_no:   from shop_no_seq, starting at 1001; existing shops are numbered in the order they opened.

ALTER TABLE shops ADD COLUMN IF NOT EXISTS shop_type TEXT NOT NULL DEFAULT 'O';
ALTER TABLE shops ADD COLUMN IF NOT EXISTS shop_no INTEGER;

DO $$ BEGIN
  ALTER TABLE shops ADD CONSTRAINT shops_shop_type_format CHECK (shop_type ~ '^[A-Z]{1,2}$');
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;

-- existing shops: the type that matches what they sell
UPDATE shops SET shop_type = CASE category
    WHEN 'grocery' THEN 'G' WHEN 'fruits-veg' THEN 'V' WHEN 'dairy-bakery' THEN 'D' WHEN 'snacks-drinks' THEN 'G'
    WHEN 'meat-fish' THEN 'M' WHEN 'pharmacy' THEN 'C' WHEN 'personal-care' THEN 'BT' WHEN 'home-kitchen' THEN 'HK'
    WHEN 'electronics' THEN 'EL' WHEN 'mobiles' THEN 'MB' WHEN 'fashion' THEN 'AP' WHEN 'stationery' THEN 'ST'
    WHEN 'pet' THEN 'PT' WHEN 'restaurant' THEN 'R' ELSE 'O' END
WHERE shop_no IS NULL;

-- existing shops: numbered 1001, 1002… in the order they opened
UPDATE shops s SET shop_no = 1000 + r.rn
FROM (SELECT id, row_number() OVER (ORDER BY id) AS rn FROM shops) r
WHERE s.id = r.id AND s.shop_no IS NULL;

CREATE SEQUENCE IF NOT EXISTS shop_no_seq START WITH 1001 OWNED BY shops.shop_no;
SELECT setval('shop_no_seq', GREATEST(1001, (SELECT COALESCE(max(shop_no), 1000) + 1 FROM shops)), false);
ALTER TABLE shops ALTER COLUMN shop_no SET DEFAULT nextval('shop_no_seq');
ALTER TABLE shops ALTER COLUMN shop_no SET NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS shops_shop_no_key ON shops (shop_no);
