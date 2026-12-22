-- Insert an admin user
insert into users (id, handle, active)
values ('did:plc:qwertyuiopasdfghjklzxcvb', 'admin.example.com', 1);

-- Assign admin role to the user
insert into users_roles (user_id, role) values ('did:plc:qwertyuiopasdfghjklzxcvb', 'admin');
