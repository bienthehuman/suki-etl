package ledger

// schema copies Suki's tables as its migrations leave them on MySQL 8.4, at
// commit 258769a. The one difference is that created_by has no foreign key,
// because the test ledger has no users table.
var schema = []string{
	"create table if not exists %s.products (" +
		"id bigint unsigned not null auto_increment primary key, " +
		"sku varchar(50) not null, " +
		"barcode varchar(50) not null, " +
		"name varchar(255) not null, " +
		"unit varchar(20) not null, " +
		"base_price bigint not null, " +
		"reorder_point int not null default 0, " +
		"is_active tinyint(1) not null default 1, " +
		"created_at timestamp null, " +
		"updated_at timestamp null, " +
		"unique key products_sku_unique (sku), " +
		"unique key products_barcode_unique (barcode), " +
		"constraint products_base_price_check check (base_price >= 0), " +
		"constraint products_reorder_point_check check (reorder_point >= 0)" +
		") engine=InnoDB",

	"create table if not exists %s.warehouses (" +
		"id bigint unsigned not null auto_increment primary key, " +
		"code varchar(30) not null, " +
		"name varchar(255) not null, " +
		"is_active tinyint(1) not null default 1, " +
		"created_at timestamp null, " +
		"updated_at timestamp null, " +
		"unique key warehouses_code_unique (code)" +
		") engine=InnoDB",

	"create table if not exists %s.stock_movements (" +
		"id bigint unsigned not null auto_increment primary key, " +
		"product_id bigint unsigned not null, " +
		"warehouse_id bigint unsigned not null, " +
		"qty int not null, " +
		"type varchar(20) not null, " +
		"reason varchar(255) null, " +
		"reference_type varchar(50) null, " +
		"reference_id bigint unsigned null, " +
		"reverses_movement_id bigint unsigned null, " +
		"created_by bigint unsigned not null, " +
		"created_at datetime not null, " +
		"key stock_movements_warehouse_id_foreign (warehouse_id), " +
		"key stock_movements_reverses_movement_id_foreign (reverses_movement_id), " +
		"key stock_movements_created_by_foreign (created_by), " +
		"key stock_movements_product_id_warehouse_id_index (product_id, warehouse_id), " +
		"key stock_movements_reference_type_reference_id_index (reference_type, reference_id), " +
		"constraint stock_movements_product_id_foreign foreign key (product_id) references products (id), " +
		"constraint stock_movements_warehouse_id_foreign foreign key (warehouse_id) references warehouses (id), " +
		"constraint stock_movements_reverses_movement_id_foreign foreign key (reverses_movement_id) references stock_movements (id), " +
		"constraint stock_movements_type_check check (type in ('receipt', 'shipment', 'return', 'adjustment', 'count', 'transfer_out', 'transfer_in')), " +
		"constraint stock_movements_qty_check check (qty <> 0), " +
		"constraint stock_movements_sign_check check ((type not in ('receipt', 'return', 'transfer_in') or qty >= 0) and (type not in ('shipment', 'transfer_out') or qty <= 0)), " +
		"constraint stock_movements_reversal_check check (reverses_movement_id is null or type = 'adjustment')" +
		") engine=InnoDB",
}
